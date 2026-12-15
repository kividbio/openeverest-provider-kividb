package provider

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

func instance(name string, replicas *int32, size string) *corev1alpha1.Instance {
	engine := corev1alpha1.ComponentSpec{Type: common.ComponentTypeKividb, Replicas: replicas}
	if size != "" {
		engine.Storage = &corev1alpha1.Storage{Size: resource.MustParse(size)}
	}
	in := &corev1alpha1.Instance{}
	in.Name = name
	in.Spec.Components = map[string]corev1alpha1.ComponentSpec{common.ComponentEngine: engine}
	return in
}

func TestEnginePods(t *testing.T) {
	if got := enginePods(instance("a", nil, "1Gi")); got != 3 {
		t.Fatalf("default: want 3 pods (master + 2 replicas), got %d", got)
	}
	if got := enginePods(instance("a", ptr.To(int32(0)), "1Gi")); got != 1 {
		t.Fatalf("0 replicas: want 1 pod, got %d", got)
	}
}

func TestClusterSpec(t *testing.T) {
	in := instance("db", ptr.To(int32(1)), "5Gi")
	engine := in.Spec.Components[common.ComponentEngine]
	spec, err := clusterSpec("db", engine, "docker.io/kividb/kividb:v1.2.2", map[string]string{"k": "v"}, replicasOf(in), 0)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Shards != nil {
		t.Errorf("single-shard topology must leave shards unset, got %d", *spec.Shards)
	}
	if spec.Replicas != 1 || spec.Image != "docker.io/kividb/kividb:v1.2.2" || spec.Port != kividbPort {
		t.Errorf("unexpected spec: %+v", spec)
	}
	if spec.Storage.Size != "5Gi" {
		t.Errorf("storage size: %q", spec.Storage.Size)
	}
	if spec.AclConfigRef == nil || spec.AclConfigRef.Name != "db" {
		t.Errorf("aclConfigRef: %+v", spec.AclConfigRef)
	}

	noStorage := instance("db", nil, "")
	if _, err := clusterSpec("db", noStorage.Spec.Components[common.ComponentEngine], "img", nil, 2, 0); err == nil {
		t.Error("missing storage size must be an error")
	}
}

func TestConnectionDetails(t *testing.T) {
	cd := connectionDetails("db", "ns", "pa55", 0)
	if cd.Host != "db-master.ns.svc" || cd.Port != "6380" || cd.Username != "default" {
		t.Errorf("unexpected details: %+v", cd)
	}
	if cd.URI != "redis://default:pa55@db-master.ns.svc:6380" {
		t.Errorf("uri: %s", cd.URI)
	}
	if cd.AdditionalProperties["replicasHost"] != "db-replicas.ns.svc" {
		t.Errorf("replicasHost: %v", cd.AdditionalProperties)
	}
}

func TestGeneratePassword(t *testing.T) {
	p, err := generatePassword(passwordLength)
	if err != nil || len(p) != passwordLength {
		t.Fatalf("got %q, %v", p, err)
	}
	for _, r := range p {
		if !strings.ContainsRune(passwordCharset, r) {
			t.Fatalf("character %q outside the charset", r)
		}
	}
}

func cluster(gen, observed int64, phase kividbv1alpha1.ClusterPhase, ready metav1.ConditionStatus, pods ...kividbv1alpha1.KividbPodStatus) *kividbv1alpha1.KividbCluster {
	c := &kividbv1alpha1.KividbCluster{}
	c.Generation = gen
	c.Status.ObservedGeneration = observed
	c.Status.Phase = phase
	c.Status.Pods = pods
	if ready != "" {
		c.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: ready, Reason: "r", Message: "m"}}
	}
	return c
}

func pod(role kividbv1alpha1.NodeRole, ready bool) kividbv1alpha1.KividbPodStatus {
	return kividbv1alpha1.KividbPodStatus{Role: role, Ready: ready}
}

func TestObserve(t *testing.T) {
	master := pod(kividbv1alpha1.RoleMaster, true)
	replica := pod(kividbv1alpha1.RoleReplica, true)

	tests := []struct {
		name          string
		c             *kividbv1alpha1.KividbCluster
		wantConverged bool
		wantAvailable controller.Availability
	}{
		{"all ready", cluster(1, 1, kividbv1alpha1.PhaseRunning, metav1.ConditionTrue, master, replica, replica), true, controller.Available},
		{"missing replica", cluster(1, 1, kividbv1alpha1.PhaseRunning, metav1.ConditionTrue, master, replica), false, controller.Available},
		{"operator behind", cluster(2, 1, kividbv1alpha1.PhaseRunning, metav1.ConditionTrue, master, replica, replica), false, controller.Available},
		{"no master", cluster(1, 1, kividbv1alpha1.PhaseProvisioning, metav1.ConditionFalse, replica), false, controller.Unavailable},
		{"no status yet", cluster(1, 0, "", ""), false, controller.Unavailable},
		{"error phase", cluster(1, 1, kividbv1alpha1.PhaseError, metav1.ConditionFalse), false, controller.Unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := observe(tt.c, 3)
			if s.Converged != tt.wantConverged {
				t.Errorf("converged = %v, want %v (message %q)", s.Converged, tt.wantConverged, s.Message)
			}
			if s.Available != tt.wantAvailable {
				t.Errorf("available = %q, want %q", s.Available, tt.wantAvailable)
			}
		})
	}
}

func TestValidateRules(t *testing.T) {
	p := New()
	tooLong := strings.Repeat("x", maxInstanceNameLength+1)

	if res := p.Validate(controller.ValidationInput{Instance: instance("ok", nil, "10Gi")}); len(res.Errors) != 0 {
		t.Errorf("valid instance rejected: %v", res.Errors)
	}
	if res := p.Validate(controller.ValidationInput{Instance: instance("ok", nil, "")}); len(res.Errors) != 1 {
		t.Errorf("missing storage: want 1 error, got %v", res.Errors)
	}
	if res := p.Validate(controller.ValidationInput{Instance: instance(tooLong, nil, "10Gi")}); len(res.Errors) != 1 {
		t.Errorf("long name: want 1 error, got %v", res.Errors)
	}
	shrunk := p.Validate(controller.ValidationInput{
		Instance: instance("ok", nil, "5Gi"),
		Old:      instance("ok", nil, "10Gi"),
	})
	if len(shrunk.Errors) != 1 {
		t.Errorf("shrinking volume: want 1 error, got %v", shrunk.Errors)
	}
}
