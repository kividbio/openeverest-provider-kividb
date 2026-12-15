package provider

import (
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
)

// runtimeScheme is the scheme the provider runs with: what the runtime
// registers itself (reconciler.NewProviderReconciler: core/v1, OpenEverest
// core and backup) plus the provider's SchemeFuncs. A type missing here
// breaks a watch at start-up ("no kind is registered") although tests with
// client-go's full scheme pass.
func runtimeScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, corev1alpha1.AddToScheme, backupv1alpha1.AddToScheme, New().Types(),
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	return scheme
}

func TestSchemeHasEveryTypeUsed(t *testing.T) {
	scheme := runtimeScheme(t)
	p := New()
	objs := []client.Object{
		&kividbv1alpha1.KividbCluster{}, &kividbv1alpha1.KividbAclConfig{},
		&kividbv1alpha1.KividbSnapshotConfig{}, &kividbv1alpha1.KividbSnapshot{},
		&batchv1.Job{}, &batchv1.CronJob{}, p.OperatorBackupType(),
	}
	for _, w := range append(p.Watches(), p.BackupWatches()...) {
		objs = append(objs, w.Object)
	}
	for _, o := range objs {
		if _, _, err := scheme.ObjectKinds(o); err != nil {
			t.Errorf("%T is not registered: %v", o, err)
		}
	}
}
