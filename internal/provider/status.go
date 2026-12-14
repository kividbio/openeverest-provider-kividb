package provider

import (
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const (
	// reasonNoMaster: no pod reports the master role and ready, so clients
	// cannot write.
	reasonNoMaster = "NoMaster"

	// reasonOperatorError: the kividb-operator is in the Error phase.
	reasonOperatorError = "OperatorError"
)

// Status reports what the provider observes about the cluster. The runtime
// derives the Instance's phase and conditions from it.
func (p *Provider) Status(c *controller.Context) (controller.Status, error) {
	cluster := &kividbv1alpha1.KividbCluster{}
	err := c.Get(cluster, c.Name())
	if apierrors.IsNotFound(err) {
		return controller.Progressing("Waiting for the KividbCluster to be created").
			WithDesiredReplicas(common.ComponentEngine, enginePods(c.Instance())), nil
	}
	if err != nil {
		return controller.Status{}, fmt.Errorf("get KividbCluster %q: %w", c.Name(), err)
	}

	status := observe(cluster, enginePods(c.Instance())).
		WithDesiredReplicas(common.ComponentEngine, enginePods(c.Instance()))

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
	if masterReady {
		status = status.WithAvailable(controller.Available)
	} else {
		status = status.WithUnavailable(reasonNoMaster, "No ready pod holds the master role")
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
