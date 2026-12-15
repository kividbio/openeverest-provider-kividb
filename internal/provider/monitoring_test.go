package provider

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

func exporterPod(name string, ready, exporter bool) *corev1.Pod {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, Labels: clusterMemberLabels("db")},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "kividb"}}},
	}
	if exporter {
		pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{
			Name: "exporter", Ports: []corev1.ContainerPort{{Name: exporterPortName, ContainerPort: 9121}},
		})
	}
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}
	return pod
}

func monitoringContext(t *testing.T, enabled bool, objs ...client.Object) *controller.Context {
	t.Helper()
	cluster := &kividbv1alpha1.KividbCluster{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: testNamespace}}
	cluster.Spec.Monitoring.Enabled = enabled
	cl := fake.NewClientBuilder().WithScheme(runtimeScheme(t)).WithObjects(append(objs, cluster)...).Build()
	in := instance("db", nil, "1Gi")
	in.Namespace = testNamespace
	return controller.NewContext(context.Background(), cl, in, common.ProviderName)
}

func TestMonitoringSources(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		pods    []client.Object
		want    int
	}{
		{"exporter off", false, []client.Object{exporterPod("db-0", true, false)}, 0},
		{"on, no pod serves yet", true, []client.Object{exporterPod("db-0", false, true), exporterPod("db-1", true, false)}, 0},
		{"on and serving", true, []client.Object{exporterPod("db-0", true, true), exporterPod("db-1", false, true)}, 1},
	} {
		sources, err := New().MonitoringSources(monitoringContext(t, tc.enabled, tc.pods...))
		if err != nil || sources == nil || len(sources.Metrics) != tc.want {
			t.Errorf("%s: want %d endpoints, got %+v, %v", tc.name, tc.want, sources, err)
		}
	}
	ep := metricsEndpoint("db")
	if ep.Component != "engine" || ep.Kind != "kividb" || ep.Port.String() != "metrics" || ep.Path != "/metrics" ||
		ep.PodSelector[controller.InstanceLabel] != "db" || ep.PodSelector[controller.ComponentLabel] != "engine" {
		t.Errorf("endpoint: got %+v", ep)
	}
}
