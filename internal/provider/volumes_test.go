package provider

import (
	"context"
	"slices"
	"sort"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition"
	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const testNamespace = "ns"

// withParameters sets spec.parameters on a replicated test Instance.
func withParameters(in *corev1alpha1.Instance, raw string) *corev1alpha1.Instance {
	in.Namespace = testNamespace
	if raw != "" {
		in.Spec.Parameters = &runtime.RawExtension{Raw: []byte(raw)}
	}
	return in
}

// memberLabels are the labels the kividb-operator puts on a cluster's pods
// and on the PersistentVolumeClaims of its StatefulSets.
func memberLabels(cluster string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "kividb",
		"app.kubernetes.io/instance":   cluster,
		"app.kubernetes.io/managed-by": "kividb-operator",
		kividbv1alpha1.ClusterLabel:    cluster,
	}
}

func pvcOf(cluster, name string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: testNamespace, Labels: memberLabels(cluster),
	}}
}

func podOf(cluster, name string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: testNamespace, Labels: memberLabels(cluster),
	}}
}

// cleanupFixture is a fake cluster holding the KividbCluster of instance
// "db" with two pods and three volumes (one of a shard that was scaled
// away), and the volume of an instance "db-two" whose name starts the same.
func cleanupFixture(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := kividbv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&kividbv1alpha1.KividbCluster{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: testNamespace}},
		podOf("db", "db-0"),
		podOf("db", "db-1"),
		pvcOf("db", "data-db-0"),
		pvcOf("db", "data-db-1"),
		pvcOf("db", "data-db-2-0"),
		pvcOf("db-two", "data-db-two-0"),
	).Build()
}

func pvcNames(t *testing.T, cl client.Client) []string {
	t.Helper()
	list := &corev1.PersistentVolumeClaimList{}
	if err := cl.List(context.Background(), list, client.InNamespace(testNamespace)); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range list.Items {
		names = append(names, p.Name)
	}
	sort.Strings(names)
	return names
}

func TestVolumesOnDelete(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want definition.VolumesOnDelete
	}{
		{"", definition.VolumesRetain},
		{`{}`, definition.VolumesRetain},
		{`{"volumesOnDelete":"Retain"}`, definition.VolumesRetain},
		{`{"volumesOnDelete":"Delete"}`, definition.VolumesDelete},
		// Never delete on a value the schema would refuse anyway.
		{`{"volumesOnDelete":"delete"}`, definition.VolumesRetain},
		{`not json`, definition.VolumesRetain},
	} {
		in := withParameters(instance("db", nil, "1Gi"), tc.raw)
		if got := volumesOnDelete(in); got != tc.want {
			t.Errorf("parameters %q: want %s, got %s", tc.raw, tc.want, got)
		}
	}
}

func TestCleanupRetainsVolumes(t *testing.T) {
	for _, raw := range []string{"", `{"volumesOnDelete":"Retain"}`} {
		cl := cleanupFixture(t)
		in := withParameters(instance("db", nil, "1Gi"), raw)
		c := controller.NewContext(context.Background(), cl, in, common.ProviderName)

		if err := New().Cleanup(c); err != nil {
			t.Fatalf("parameters %q: Cleanup: %v", raw, err)
		}
		exists, err := c.Exists(&kividbv1alpha1.KividbCluster{}, "db")
		if err != nil || exists {
			t.Fatalf("parameters %q: the KividbCluster must be deleted (exists=%v, err=%v)", raw, exists, err)
		}
		want := []string{"data-db-0", "data-db-1", "data-db-2-0", "data-db-two-0"}
		if got := pvcNames(t, cl); !slices.Equal(got, want) {
			t.Errorf("parameters %q: volumes must all stay: want %v, got %v", raw, want, got)
		}
	}
}

func TestCleanupDeletesVolumes(t *testing.T) {
	cl := cleanupFixture(t)
	in := withParameters(instance("db", nil, "1Gi"), `{"volumesOnDelete":"Delete"}`)
	c := controller.NewContext(context.Background(), cl, in, common.ProviderName)
	p := New()

	// The pods still run: Cleanup waits and deletes no volume.
	err := p.Cleanup(c)
	if !controller.IsWaitError(err) {
		t.Fatalf("with pods running: want a wait, got %v", err)
	}
	if got := pvcNames(t, cl); len(got) != 4 {
		t.Fatalf("no volume may go while pods run, got %v", got)
	}

	// The pods are gone: the instance's volumes are deleted, all shards'.
	for _, name := range []string{"db-0", "db-1"} {
		if err := cl.Delete(context.Background(), podOf("db", name)); err != nil {
			t.Fatal(err)
		}
	}
	err = p.Cleanup(c)
	if !controller.IsWaitError(err) {
		t.Fatalf("after deleting the volumes: want a wait until they are gone, got %v", err)
	}
	if got, want := pvcNames(t, cl), []string{"data-db-two-0"}; !slices.Equal(got, want) {
		t.Fatalf("only the other instance's volume may stay: want %v, got %v", want, got)
	}

	// Nothing left: Cleanup is done.
	if err := p.Cleanup(c); err != nil {
		t.Fatalf("with no volume left: want done, got %v", err)
	}
}

func TestCleanupWaitsForTheCluster(t *testing.T) {
	cl := cleanupFixture(t)
	// A finalizer keeps the KividbCluster after the delete, as the
	// operator's own finalizer does while it tears the cluster down.
	kc := &kividbv1alpha1.KividbCluster{}
	if err := cl.Get(context.Background(), client.ObjectKey{Namespace: testNamespace, Name: "db"}, kc); err != nil {
		t.Fatal(err)
	}
	kc.Finalizers = []string{"kividb.io/test"}
	if err := cl.Update(context.Background(), kc); err != nil {
		t.Fatal(err)
	}
	in := withParameters(instance("db", nil, "1Gi"), `{"volumesOnDelete":"Delete"}`)
	c := controller.NewContext(context.Background(), cl, in, common.ProviderName)

	if err := New().Cleanup(c); !controller.IsWaitError(err) {
		t.Fatalf("while the KividbCluster is still there: want a wait, got %v", err)
	}
	if got := pvcNames(t, cl); len(got) != 4 {
		t.Fatalf("no volume may go before the KividbCluster, got %v", got)
	}
}
