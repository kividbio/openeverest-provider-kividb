package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// Growing a volume: the provider patches the size of the instance's
// PersistentVolumeClaims itself (kividb-operator 0.7.1 cannot: a
// StatefulSet's volumeClaimTemplates are immutable), when their
// StorageClass allows expansion.
// +kubebuilder:rbac:groups=storage.k8s.io,resources=storageclasses,verbs=get;list;watch

var _ controller.ReferenceValidator = (*Provider)(nil)

// notExpandable is in the message of a resize the StorageClass refuses;
// Validate lets the size go back down while the Instance carries it.
const notExpandable = "does not allow volume expansion"

var storageSizePath = componentsPath.Key(common.ComponentEngine).Child("storage", "size")

// volumes is what the instance's claims look like against the size asked.
type volumes struct {
	desired resource.Quantity
	// largest is the largest size a claim asks for now.
	largest resource.Quantity
	// grow are claims below the size whose class allows expansion.
	grow []corev1.PersistentVolumeClaim
	// blocked maps a class that does not allow expansion to its claims
	// below the size.
	blocked map[string][]string
	// growing are claims that ask for the size but are not that large yet.
	growing []string
}

// checkVolumes lists the instance's claims and their classes.
func checkVolumes(c *controller.Context) (*volumes, error) {
	engine := c.Instance().Spec.Components[common.ComponentEngine]
	if engine.Storage == nil || engine.Storage.Size.IsZero() {
		return nil, nil
	}
	v := &volumes{desired: engine.Storage.Size, blocked: map[string][]string{}}
	pvcs := &corev1.PersistentVolumeClaimList{}
	if err := c.List(pvcs, clusterMemberLabels(c.Name())); err != nil {
		return nil, err
	}
	expandable := map[string]bool{}
	for _, pvc := range pvcs.Items {
		if pvc.DeletionTimestamp != nil {
			continue
		}
		req := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		if req.Cmp(v.largest) > 0 {
			v.largest = req
		}
		if req.Cmp(v.desired) >= 0 {
			if capacity, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok && capacity.Cmp(req) < 0 {
				v.growing = append(v.growing, pvc.Name)
			}
			continue
		}
		class := ""
		if pvc.Spec.StorageClassName != nil {
			class = *pvc.Spec.StorageClassName
		}
		allowed, seen := expandable[class]
		if !seen {
			var err error
			if allowed, err = classAllowsExpansion(c, class); err != nil {
				return nil, err
			}
			expandable[class] = allowed
		}
		if allowed {
			v.grow = append(v.grow, pvc)
		} else {
			v.blocked[class] = append(v.blocked[class], pvc.Name)
		}
	}
	return v, nil
}

// classAllowsExpansion reads the StorageClass's allowVolumeExpansion. A
// claim without a class, or with one that is gone, cannot be grown.
func classAllowsExpansion(c *controller.Context, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	class := &storagev1.StorageClass{}
	if err := c.Client().Get(c.Context(), client.ObjectKey{Name: name}, class); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return class.AllowVolumeExpansion != nil && *class.AllowVolumeExpansion, nil
}

// ValidateReferences checks the size against the volumes there are: it
// cannot be grown on a class that does not allow expansion, and it cannot
// go below what the volumes already are. At admission the runtime shows
// these as warnings; before Sync they hold the Instance with the message.
func (p *Provider) ValidateReferences(c *controller.Context) (field.ErrorList, error) {
	v, err := checkVolumes(c)
	if err != nil || v == nil {
		return nil, err
	}
	var errs field.ErrorList
	if len(v.blocked) > 0 {
		classes := make([]string, 0, len(v.blocked))
		for class := range v.blocked {
			if class == "" {
				class = "(none)"
			}
			classes = append(classes, class)
		}
		sort.Strings(classes)
		errs = append(errs, field.Invalid(storageSizePath, v.desired.String(), fmt.Sprintf(
			"StorageClass %s %s (allowVolumeExpansion is not true), so the volumes stay at %s: set the size back to %s, or move the data to a new Instance on a class that allows expansion",
			strings.Join(classes, ", "), notExpandable, v.largest.String(), v.largest.String())))
	}
	if v.desired.Cmp(v.largest) < 0 {
		errs = append(errs, field.Invalid(storageSizePath, v.desired.String(), fmt.Sprintf(
			"the volumes are %s already, and a volume cannot shrink", v.largest.String())))
	}
	return errs, nil
}

// growVolumes asks for the new size on every claim below it whose class
// allows expansion; the class's driver does the rest. New claims (a scale
// up) come from the StatefulSet's template at the size the cluster was
// created with, and are grown the same way.
func growVolumes(c *controller.Context) error {
	v, err := checkVolumes(c)
	if err != nil || v == nil {
		return err
	}
	for i := range v.grow {
		pvc := &v.grow[i]
		patch := client.MergeFrom(pvc.DeepCopy())
		if pvc.Spec.Resources.Requests == nil {
			pvc.Spec.Resources.Requests = corev1.ResourceList{}
		}
		pvc.Spec.Resources.Requests[corev1.ResourceStorage] = v.desired
		if err := c.Client().Patch(c.Context(), pvc, patch); err != nil {
			return fmt.Errorf("grow volume %s to %s: %w", pvc.Name, v.desired.String(), err)
		}
		log.FromContext(c.Context()).Info("Growing volume", "pvc", pvc.Name, "size", v.desired.String())
	}
	return nil
}

// withResizing reports a resize in progress as the StorageResizing
// operation: claims asked for more than they have.
func withResizing(c *controller.Context, status controller.Status) (controller.Status, error) {
	v, err := checkVolumes(c)
	if err != nil || v == nil {
		return status, err
	}
	n := len(v.grow) + len(v.growing)
	if n == 0 {
		return status, nil
	}
	status = status.WithOperation(corev1alpha1.ConditionStorageResizing, "Resizing",
		fmt.Sprintf("Growing %d volume(s) to %s", n, v.desired.String()))
	status.Converged = false
	return status, nil
}

// clusterVolumeWatch reconciles the Instance when one of its claims
// changes, so the end of a resize is seen. The StatefulSet, not the
// Instance, owns the claims; they carry the cluster's name.
func clusterVolumeWatch() controller.WatchConfig {
	return controller.WatchExternal(&corev1.PersistentVolumeClaim{},
		handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
			name := obj.GetLabels()[kividbv1alpha1.ClusterLabel]
			if name == "" {
				return nil
			}
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}}}
		}),
		predicate.NewPredicateFuncs(func(obj client.Object) bool {
			return obj.GetLabels()[kividbv1alpha1.ClusterLabel] != ""
		}),
	)
}

// resizeRefusedBefore reports whether the previous Instance was held
// because its StorageClass does not allow expansion: then the size may go
// back down to what the volumes are.
func resizeRefusedBefore(old *corev1alpha1.Instance) bool {
	cond := meta.FindStatusCondition(old.Status.Conditions, corev1alpha1.ConditionReferencesResolved)
	return cond != nil && cond.Status == "False" && strings.Contains(cond.Message, notExpandable)
}
