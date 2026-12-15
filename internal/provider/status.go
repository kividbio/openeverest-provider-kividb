package provider

import (
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const (
	// reasonNoMaster: no pod reports the master role and ready, so clients
	// cannot write.
	reasonNoMaster = "NoMaster"

	// reasonOperatorError: the kividb-operator is in the Error phase.
	reasonOperatorError = "OperatorError"

	// reasonClusterNotOK: a sharded cluster whose cluster_state is not ok,
	// so some hash slots have no master.
	reasonClusterNotOK = "ClusterStateNotOK"

	// clusterStateOK is cluster_state when every slot is served.
	clusterStateOK = "ok"
)

// Status reports what the provider observes about the cluster. The runtime
// derives the Instance's phase and conditions from it.
func (p *Provider) Status(c *controller.Context) (controller.Status, error) {
	cluster := &kividbv1alpha1.KividbCluster{}
	err := c.Get(cluster, c.Name())
	// An Instance seeded from a Backup is restoring until the runtime's
	// seeding Restore is done.
	ds := c.GetDataSourceStatus()
	seeding := ds != nil && !ds.Done
	if apierrors.IsNotFound(err) {
		if seeding {
			return controller.Restoring(dataSourceMessage(ds)).
				WithDesiredReplicas(common.ComponentEngine, enginePods(c.Instance())), nil
		}
		return controller.Progressing("Waiting for the KividbCluster to be created").
			WithDesiredReplicas(common.ComponentEngine, enginePods(c.Instance())), nil
	}
	if err != nil {
		return controller.Status{}, fmt.Errorf("get KividbCluster %q: %w", c.Name(), err)
	}

	status := observe(cluster, enginePods(c.Instance())).
		WithDesiredReplicas(common.ComponentEngine, enginePods(c.Instance()))
	if seeding {
		status = status.WithOperation(corev1alpha1.ConditionRestoring, corev1alpha1.ConditionRestoring, dataSourceMessage(ds))
		if status.Message == "" {
			status.Message = dataSourceMessage(ds)
		}
		status.Converged = false
	}
	if status, err = withResizing(c, status); err != nil {
		return controller.Status{}, fmt.Errorf("check volume sizes: %w", err)
	}

	// Report the connection details as soon as clients can connect, not only
	// once the cluster has converged.
	if status.Available != controller.Available {
		return status, nil
	}
	details, err := buildConnectionDetails(c)
	if err != nil {
		return controller.Status{}, fmt.Errorf("build connection details: %w", err)
	}
	status.ConnectionDetails = details
	return status, nil
}

// observe turns the KividbCluster status into the facts the provider reports.
// desiredPods is how many engine pods the Instance asks for.
func observe(cluster *kividbv1alpha1.KividbCluster, desiredPods int32) controller.Status {
	var status controller.Status

	masterReady, readyPods := podCounts(cluster)
	switch {
	case !masterReady:
		status = status.WithUnavailable(reasonNoMaster, "No ready pod holds the master role")
	case cluster.Spec.Shards != nil && (cluster.Status.Cluster == nil || cluster.Status.Cluster.State != clusterStateOK):
		// A sharded cluster serves every key only once every slot has a
		// master: cluster_state ok.
		status = status.WithUnavailable(reasonClusterNotOK, "The KiviDB cluster does not serve every hash slot yet")
	default:
		status = status.WithAvailable(controller.Available)
	}

	ready := meta.FindStatusCondition(cluster.Status.Conditions, "Ready")
	switch {
	case cluster.Status.Phase == kividbv1alpha1.PhaseError:
		msg := "The kividb-operator reports an error"
		if ready != nil && ready.Message != "" {
			msg = ready.Message
		}
		status = status.WithProblem(reasonOperatorError, msg)
		status.Message = msg
	case cluster.Status.ObservedGeneration < cluster.Generation:
		status.Message = "Waiting for the kividb-operator to apply the latest configuration"
	case ready == nil:
		status.Message = "Waiting for the kividb-operator to start creating the cluster"
	case ready.Status != metav1.ConditionTrue:
		status.Message = fmt.Sprintf("The cluster is %s: %s", phaseOrUnknown(cluster), readyMessage(ready))
	case cluster.Status.Phase != kividbv1alpha1.PhaseRunning:
		status.Message = fmt.Sprintf("The cluster is %s", phaseOrUnknown(cluster))
	case readyPods < desiredPods:
		status.Message = fmt.Sprintf("%d of %d pods are ready", readyPods, desiredPods)
	case cluster.Status.Cluster != nil && cluster.Status.Cluster.Rebalance != nil:
		// A change of the shard count is not done until its slots have moved.
		rb := cluster.Status.Cluster.Rebalance
		status.Message = fmt.Sprintf("Changing the shard count from %d to %d: %s", rb.From, rb.To, rb.Phase)
	}
	status.Converged = status.Message == ""
	return status
}

// podCounts reports whether the master pod is ready and how many pods are.
func podCounts(cluster *kividbv1alpha1.KividbCluster) (masterReady bool, readyPods int32) {
	for _, pod := range cluster.Status.Pods {
		if !pod.Ready {
			continue
		}
		readyPods++
		if pod.Role == kividbv1alpha1.RoleMaster {
			masterReady = true
		}
	}
	return masterReady, readyPods
}

// dataSourceMessage says what the seeding from a Backup waits for.
func dataSourceMessage(ds *controller.DataSourceStatus) string {
	if ds.Message != "" {
		return ds.Message
	}
	return "Restoring the backup the Instance is created from"
}

func phaseOrUnknown(cluster *kividbv1alpha1.KividbCluster) string {
	if cluster.Status.Phase == "" {
		return "not yet reporting a phase"
	}
	return string(cluster.Status.Phase)
}

func readyMessage(cond *metav1.Condition) string {
	if cond.Message != "" {
		return cond.Message
	}
	return cond.Reason
}
