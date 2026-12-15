package provider

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// shardedInstance returns a sharded Instance; params is the raw JSON of the
// topology parameters, or "" for none.
func shardedInstance(name string, replicas *int32, params string) *corev1alpha1.Instance {
	in := instance(name, replicas, "1Gi")
	in.Spec.Topology = &corev1alpha1.TopologySpec{Type: common.TopologySharded}
	if params != "" {
		in.Spec.Topology.Parameters = &runtime.RawExtension{Raw: []byte(params)}
	}
	return in
}

func TestShardedPods(t *testing.T) {
	tests := []struct {
		name string
		in   *corev1alpha1.Instance
		want int32
	}{
		{"defaults: 3 shards x (1 replica + master)", shardedInstance("a", nil, ""), 6},
		{"2 shards, 0 replicas", shardedInstance("a", ptr.To(int32(0)), `{"shards":2}`), 2},
		{"4 shards, 2 replicas", shardedInstance("a", ptr.To(int32(2)), `{"shards":4}`), 12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := enginePods(tt.in); got != tt.want {
				t.Errorf("enginePods = %d, want %d", got, tt.want)
			}
		})
	}
	if got := shardsOf(instance("a", nil, "1Gi")); got != 0 {
		t.Errorf("replicated Instance: shardsOf = %d, want 0", got)
	}
}

func TestShardedClusterSpec(t *testing.T) {
	in := shardedInstance("db", ptr.To(int32(1)), `{"shards":2}`)
	spec, err := clusterSpec("db", in.Spec.Components[common.ComponentEngine], "img", nil, replicasOf(in), shardsOf(in))
	if err != nil {
		t.Fatal(err)
	}
	if spec.Shards == nil || *spec.Shards != 2 || spec.Replicas != 1 {
		t.Errorf("want shards 2, replicas 1; got shards %v, replicas %d", spec.Shards, spec.Replicas)
	}
}

func TestShardedConnectionDetails(t *testing.T) {
	cd := connectionDetails("db", "ns", "pa55", 3)
	if cd.Host != "db.ns.svc" {
		t.Errorf("sharded host: want the seed Service db.ns.svc, got %s", cd.Host)
	}
	if cd.AdditionalProperties["clusterMode"] != "true" || cd.AdditionalProperties["shards"] != "3" {
		t.Errorf("additional properties: %v", cd.AdditionalProperties)
	}
	if _, ok := connectionDetails("db", "ns", "pa55", 0).AdditionalProperties["clusterMode"]; ok {
		t.Error("a replicated cluster must not report clusterMode")
	}
}

func TestObserveSharded(t *testing.T) {
	master := pod(kividbv1alpha1.RoleMaster, true)
	replica := pod(kividbv1alpha1.RoleReplica, true)
	sharded := func(state string) *kividbv1alpha1.KividbCluster {
		c := cluster(1, 1, kividbv1alpha1.PhaseRunning, metav1.ConditionTrue, master, replica, master, replica)
		c.Spec.Shards = ptr.To(int32(2))
		if state != "" {
			c.Status.Cluster = &kividbv1alpha1.ClusterModeStatus{State: state}
		}
		return c
	}
	if s := observe(sharded("ok"), 4); s.Available != controller.Available || !s.Converged {
		t.Errorf("cluster_state ok: available %q converged %v (%q)", s.Available, s.Converged, s.Message)
	}
	if s := observe(sharded("fail"), 4); s.Available != controller.Unavailable {
		t.Errorf("cluster_state fail: available %q, want Unavailable", s.Available)
	}
	if s := observe(sharded(""), 4); s.Available != controller.Unavailable {
		t.Errorf("no cluster status yet: available %q, want Unavailable", s.Available)
	}
	moving := sharded("ok")
	moving.Status.Cluster.Rebalance = &kividbv1alpha1.RebalanceStatus{From: 2, To: 3, Phase: kividbv1alpha1.RebalanceMovingSlots}
	if s := observe(moving, 4); s.Available != controller.Available || s.Converged {
		t.Errorf("slots moving: want available and not converged, got %q %v", s.Available, s.Converged)
	}
}

func TestValidateSharded(t *testing.T) {
	p := New()
	if res := p.Validate(controller.ValidationInput{Instance: shardedInstance("ok", ptr.To(int32(1)), `{"shards":3}`)}); len(res.Errors) != 0 {
		t.Errorf("valid sharded Instance rejected: %v", res.Errors)
	}
	// 9 shards x (2 + 1) = 27 pods, over the operator's 24.
	if res := p.Validate(controller.ValidationInput{Instance: shardedInstance("big", ptr.To(int32(2)), `{"shards":9}`)}); len(res.Errors) != 1 {
		t.Errorf("27 pods: want 1 error, got %v", res.Errors)
	}
	changed := p.Validate(controller.ValidationInput{
		Instance: shardedInstance("ok", nil, ""),
		Old:      instance("ok", nil, "1Gi"),
	})
	if len(changed.Errors) != 1 || changed.Errors[0].Field != "spec.topology.type" {
		t.Errorf("replication -> sharded: want 1 error on spec.topology.type, got %v", changed.Errors)
	}
}
