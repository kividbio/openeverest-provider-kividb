package provider

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/intstr"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// The runtime reads the Instance's monitoring bindings, destinations and
// classes to say which sources are required, and patches binding status.
// It reads the kube-system namespace's UID for the sources' cluster
// identity.
// +kubebuilder:rbac:groups=monitoring.openeverest.io,resources=monitoringclasses;monitoringdestinations;monitoringbindings,verbs=get;list;watch
// +kubebuilder:rbac:groups=monitoring.openeverest.io,resources=monitoringbindings/status,verbs=patch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get

const (
	// exporterPortName is the container port kividb-operator 0.7.1 gives
	// the redis_exporter sidecar (9121) with spec.monitoring.enabled.
	exporterPortName    = "metrics"
	exporterMetricsPath = "/metrics"
	// componentKind is Provider.spec.componentTypes.kividb.kind
	// (definition/provider.yaml).
	componentKind = "kividb"
)

var _ controller.MonitoringSourcesProvider = (*Provider)(nil)

// MonitoringSources implements controller.MonitoringSourcesProvider. KiviDB
// serves no OpenMetrics itself (metrics: Exporter in
// definition/monitoring.yaml): the operator's redis_exporter sidecar does,
// in every pod. Its endpoint is published while the live KividbCluster runs
// the sidecar and a pod running it is ready, so a rolling restart keeps it
// published. Monitoring extensions turn it into scrape objects.
func (p *Provider) MonitoringSources(c *controller.Context) (*corev1alpha1.MonitoringSources, error) {
	sources := &corev1alpha1.MonitoringSources{}
	live, err := liveCluster(c)
	if err != nil || live == nil || !live.Spec.Monitoring.Enabled {
		return sources, err
	}
	serving, err := exporterServing(c)
	if err != nil || !serving {
		return sources, err
	}
	sources.Metrics = []corev1alpha1.MetricsEndpoint{metricsEndpoint(c.Name())}
	return sources, nil
}

// metricsEndpoint is the exporter endpoint of the instance's engine pods.
func metricsEndpoint(instance string) corev1alpha1.MetricsEndpoint {
	return corev1alpha1.MetricsEndpoint{
		Component: common.ComponentEngine,
		Kind:      componentKind,
		PodSelector: map[string]string{
			controller.InstanceLabel:  instance,
			controller.ComponentLabel: common.ComponentEngine,
		},
		Port:   intstr.FromString(exporterPortName),
		Path:   exporterMetricsPath,
		Scheme: "http",
	}
}

// exporterRequired says whether the pods run the exporter sidecar this
// pass: while the metrics source policy is Always or a bound class requires
// metrics; while that is unresolved, as the live KividbCluster has it
// (turning the sidecar off and on again would roll the pods twice).
func exporterRequired(c *controller.Context) (bool, error) {
	req, err := c.RequiredSources()
	if err != nil {
		return false, fmt.Errorf("reading what the monitoring destinations require: %w", err)
	}
	live, err := liveCluster(c)
	if err != nil {
		return false, err
	}
	return req.Metrics.Else(live != nil && live.Spec.Monitoring.Enabled), nil
}

// exporterServing reports whether a ready pod of the instance has the
// exporter's port.
func exporterServing(c *controller.Context) (bool, error) {
	pods := &corev1.PodList{}
	if err := c.List(pods, clusterMemberLabels(c.Name())); err != nil {
		return false, fmt.Errorf("listing the pods: %w", err)
	}
	for i := range pods.Items {
		if podReady(&pods.Items[i]) && hasPort(&pods.Items[i], exporterPortName) {
			return true, nil
		}
	}
	return false, nil
}

func podReady(pod *corev1.Pod) bool {
	if pod.DeletionTimestamp != nil {
		return false
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func hasPort(pod *corev1.Pod, name string) bool {
	for _, container := range pod.Spec.Containers {
		for _, port := range container.Ports {
			if port.Name == name {
				return true
			}
		}
	}
	return false
}

// liveCluster is the KividbCluster as the cluster holds it, nil before it
// exists.
func liveCluster(c *controller.Context) (*kividbv1alpha1.KividbCluster, error) {
	cluster := &kividbv1alpha1.KividbCluster{}
	if err := c.Get(cluster, c.Name()); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get KividbCluster %q: %w", c.Name(), err)
	}
	return cluster, nil
}
