package provider

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

func storageClass(name string, expandable bool) *storagev1.StorageClass {
	return &storagev1.StorageClass{
		ObjectMeta:           metav1.ObjectMeta{Name: name},
		Provisioner:          "example.com/csi",
		AllowVolumeExpansion: ptr.To(expandable),
	}
}

func claim(name, class, size string) *corev1.PersistentVolumeClaim {
	pvc := pvcOf("db", name)
	pvc.Spec.StorageClassName = ptr.To(class)
	pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)}
	pvc.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)}
	return pvc
}

func resizeContext(t *testing.T, size string, objs ...client.Object) (*controller.Context, client.Client) {
	t.Helper()
	cl := fake.NewClientBuilder().WithScheme(runtimeScheme(t)).WithObjects(objs...).Build()
	in := instance("db", nil, size)
	in.Namespace = testNamespace
	return controller.NewContext(context.Background(), cl, in, common.ProviderName), cl
}

func requestOf(t *testing.T, cl client.Client, name string) string {
	t.Helper()
	pvc := &corev1.PersistentVolumeClaim{}
	if err := cl.Get(context.Background(), client.ObjectKey{Namespace: testNamespace, Name: name}, pvc); err != nil {
		t.Fatal(err)
	}
	q := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	return q.String()
}

func TestGrowVolumes(t *testing.T) {
	c, cl := resizeContext(t, "2Gi", storageClass("fast", true),
		claim("data-db-0", "fast", "1Gi"), claim("data-db-1", "fast", "1Gi"))
	if errs, err := New().ValidateReferences(c); err != nil || len(errs) != 0 {
		t.Fatalf("expandable class: got %v, %v", errs, err)
	}
	status, err := withResizing(c, controller.Status{Converged: true})
	if err != nil || status.Converged || len(status.Operations) != 1 ||
		status.Operations[0].Type != corev1alpha1.ConditionStorageResizing {
		t.Errorf("before the patch: want StorageResizing, got %+v, %v", status, err)
	}
	if err := growVolumes(c); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data-db-0", "data-db-1"} {
		if got := requestOf(t, cl, name); got != "2Gi" {
			t.Errorf("%s: want 2Gi, got %s", name, got)
		}
	}
	// Asked for, not there yet: still resizing.
	status, _ = withResizing(c, controller.Status{Converged: true})
	if status.Converged || len(status.Operations) != 1 {
		t.Errorf("while the driver grows them: got %+v", status)
	}
}

func TestGrowVolumesDone(t *testing.T) {
	c, _ := resizeContext(t, "2Gi", storageClass("fast", true), claim("data-db-0", "fast", "2Gi"))
	status, err := withResizing(c, controller.Status{Converged: true})
	if err != nil || !status.Converged || len(status.Operations) != 0 {
		t.Errorf("at the size: got %+v, %v", status, err)
	}
}

func TestResizeNotExpandable(t *testing.T) {
	c, cl := resizeContext(t, "2Gi", storageClass("standard", false), claim("data-db-0", "standard", "1Gi"))
	errs, err := New().ValidateReferences(c)
	if err != nil || len(errs) != 1 || errs[0].Field != "spec.components[engine].storage.size" ||
		!strings.Contains(errs[0].Detail, "StorageClass standard does not allow volume expansion") ||
		!strings.Contains(errs[0].Detail, "set the size back to 1Gi") {
		t.Fatalf("not expandable: got %v, %v", errs, err)
	}
	if err := growVolumes(c); err != nil {
		t.Fatal(err)
	}
	if got := requestOf(t, cl, "data-db-0"); got != "1Gi" {
		t.Errorf("not expandable: the claim must stay at 1Gi, got %s", got)
	}
}

func TestResizeShrinkBelowVolumes(t *testing.T) {
	c, _ := resizeContext(t, "1Gi", storageClass("fast", true), claim("data-db-0", "fast", "2Gi"))
	errs, err := New().ValidateReferences(c)
	if err != nil || len(errs) != 1 || !strings.Contains(errs[0].Detail, "volumes are 2Gi already") {
		t.Errorf("below the volumes: got %v, %v", errs, err)
	}
}

func TestResizeRefusedBefore(t *testing.T) {
	old := instance("db", nil, "2Gi")
	if resizeRefusedBefore(old) {
		t.Error("no condition")
	}
	old.Status.Conditions = []metav1.Condition{{Type: corev1alpha1.ConditionReferencesResolved, Status: metav1.ConditionFalse,
		Message: "spec.components[engine].storage.size: Invalid value: \"2Gi\": StorageClass standard does not allow volume expansion"}}
	if !resizeRefusedBefore(old) {
		t.Error("held for a class that does not allow expansion")
	}
	in := instance("db", nil, "1Gi")
	errs := New().Validate(controller.ValidationInput{Instance: in, Old: old}).Errors
	if len(errs) != 0 {
		t.Errorf("going back down after the refusal: got %v", errs)
	}
	old.Status.Conditions = nil
	if errs := New().Validate(controller.ValidationInput{Instance: in, Old: old}).Errors; len(errs) != 1 {
		t.Errorf("a plain shrink is still refused: got %v", errs)
	}
}
