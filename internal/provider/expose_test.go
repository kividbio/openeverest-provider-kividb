package provider

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// withService sets spec.components.engine.service.
func withService(in *corev1alpha1.Instance, svc *corev1alpha1.Service) *corev1alpha1.Instance {
	engine := in.Spec.Components[common.ComponentEngine]
	engine.Service = svc
	in.Spec.Components[common.ComponentEngine] = engine
	return in
}

func TestMasterService(t *testing.T) {
	in := instance("db", nil, "1Gi")
	if got := masterService(in.Spec.Components[common.ComponentEngine]); got.Type != "" || got.Annotations != nil {
		t.Errorf("no service: got %+v", got)
	}
	withService(in, &corev1alpha1.Service{
		ServiceType:         corev1.ServiceTypeLoadBalancer,
		Annotations:         map[string]string{"a": "b"},
		LoadBalancerService: &corev1alpha1.LoadBalancerService{SourceRanges: corev1alpha1.SourceRanges{"10.0.0.0/8"}},
	})
	got := masterService(in.Spec.Components[common.ComponentEngine])
	if got.Type != corev1.ServiceTypeLoadBalancer || got.Annotations["a"] != "b" || len(got.LoadBalancerSourceRanges) != 1 {
		t.Errorf("load balancer: got %+v", got)
	}
	withService(in, &corev1alpha1.Service{ServiceType: corev1.ServiceTypeNodePort})
	if got := masterService(in.Spec.Components[common.ComponentEngine]); got.Type != corev1.ServiceTypeNodePort || got.LoadBalancerSourceRanges != nil {
		t.Errorf("node port: got %+v", got)
	}
}

func TestValidateService(t *testing.T) {
	lb := func(ranges ...string) *corev1alpha1.Service {
		return &corev1alpha1.Service{ServiceType: corev1.ServiceTypeLoadBalancer,
			LoadBalancerService: &corev1alpha1.LoadBalancerService{SourceRanges: ranges}}
	}
	for _, tc := range []struct {
		name    string
		in      *corev1alpha1.Instance
		wantErr string
	}{
		{"no service", instance("db", nil, "1Gi"), ""},
		{"cluster ip", withService(instance("db", nil, "1Gi"), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeClusterIP}), ""},
		{"node port", withService(instance("db", nil, "1Gi"), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeNodePort}), ""},
		{"load balancer", withService(instance("db", nil, "1Gi"), lb("10.0.0.0/8")), ""},
		{"external name", withService(instance("db", nil, "1Gi"), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeExternalName}), "Unsupported value"},
		{"ranges on node port", withService(instance("db", nil, "1Gi"), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeNodePort,
			LoadBalancerService: &corev1alpha1.LoadBalancerService{SourceRanges: corev1alpha1.SourceRanges{"10.0.0.0/8"}}}), "LoadBalancer only"},
		{"sharded cluster ip", withService(shardedInstance("db", nil, `{"shards":2}`), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeClusterIP}), ""},
		{"sharded load balancer", withService(shardedInstance("db", nil, `{"shards":2}`), lb()), "reachable inside the Kubernetes cluster only"},
		{"sharded node port", withService(shardedInstance("db", nil, `{"shards":2}`), &corev1alpha1.Service{ServiceType: corev1.ServiceTypeNodePort}), "reachable inside the Kubernetes cluster only"},
		{"sharded annotations", withService(shardedInstance("db", nil, `{"shards":2}`), &corev1alpha1.Service{Annotations: map[string]string{"a": "b"}}), "without annotations"},
	} {
		errs := validateService(tc.in)
		switch {
		case tc.wantErr == "" && len(errs) != 0:
			t.Errorf("%s: want no error, got %v", tc.name, errs)
		case tc.wantErr != "" && (len(errs) == 0 || !strings.Contains(errs.ToAggregate().Error(), tc.wantErr)):
			t.Errorf("%s: want %q, got %v", tc.name, tc.wantErr, errs)
		}
	}
}

func TestExternalAddress(t *testing.T) {
	ports := []corev1.ServicePort{{Name: "kividb", Port: 6380, NodePort: 31380}, {Name: "tls", Port: 6443, NodePort: 31443}}

	cd := connectionDetails("db", "ns", "pw", 0)
	externalAddress(&corev1.Service{Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort, Ports: ports}}, false, &cd)
	if cd.AdditionalProperties["externalPort"] != "31380" || cd.AdditionalProperties["exposure"] != "NodePort" {
		t.Errorf("node port: got %v", cd.AdditionalProperties)
	}
	cd = connectionDetails("db", "ns", "pw", 0)
	externalAddress(&corev1.Service{Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort, Ports: ports}}, true, &cd)
	if cd.AdditionalProperties["externalPort"] != "31443" {
		t.Errorf("node port with TLS: got %v", cd.AdditionalProperties)
	}

	pending := &corev1.Service{Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Ports: ports}}
	cd = connectionDetails("db", "ns", "pw", 0)
	externalAddress(pending, false, &cd)
	if _, ok := cd.AdditionalProperties["externalHost"]; ok {
		t.Errorf("no address yet: got %v", cd.AdditionalProperties)
	}
	ready := pending.DeepCopy()
	ready.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: "lb.example"}}
	externalAddress(ready, false, &cd)
	if cd.AdditionalProperties["externalHost"] != "lb.example" || cd.AdditionalProperties["externalPort"] != "6380" ||
		cd.AdditionalProperties["exposure"] != "LoadBalancer" {
		t.Errorf("load balancer: got %v", cd.AdditionalProperties)
	}
}

func TestClusterServiceWatch(t *testing.T) {
	w := clusterServiceWatch()
	if w.Owned || w.Handler == nil || len(w.Predicates) != 1 {
		t.Fatalf("watch: got %+v", w)
	}
	svc := func(name, cluster string) client.Object {
		s := &corev1.Service{}
		s.Name, s.Namespace = name, "ns"
		if cluster != "" {
			s.Labels = map[string]string{kividbv1alpha1.ClusterLabel: cluster}
		}
		return s
	}
	p := w.Predicates[0]
	if !p.Create(event.CreateEvent{Object: svc("db-master", "db")}) {
		t.Error("the master Service of db must pass")
	}
	if p.Create(event.CreateEvent{Object: svc("db-replicas", "db")}) || p.Create(event.CreateEvent{Object: svc("web", "")}) {
		t.Error("other Services must not pass")
	}
}
