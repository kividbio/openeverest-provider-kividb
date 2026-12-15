package provider

import (
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition"
)

// volumesOnDelete returns what Cleanup does with the Instance's volumes:
// spec.parameters.volumesOnDelete, Retain when unset. Anything but Delete
// counts as Retain, so a payload that does not decode never loses data (the
// runtime checks the payload against the published schema before Sync).
func volumesOnDelete(in *corev1alpha1.Instance) definition.VolumesOnDelete {
	var params definition.Parameters
	if raw := in.Spec.Parameters; raw != nil && len(raw.Raw) > 0 {
		_ = json.Unmarshal(raw.Raw, &params)
	}
	if params.VolumesOnDelete == definition.VolumesDelete {
		return definition.VolumesDelete
	}
	return definition.VolumesRetain
}

// clusterMemberLabels selects the objects the kividb-operator creates for the
// KiviDB pods of the cluster named instance, and the PersistentVolumeClaims of
// their StatefulSets' volumeClaimTemplates, in every shard (kividb-operator
// internal/controller/names.go, commonLabels). The cluster label carries the
// exact name, so another instance whose name starts the same is not matched.
// Backup and bootstrap Jobs carry other app.kubernetes.io/name values.
func clusterMemberLabels(instance string) client.MatchingLabels {
	return client.MatchingLabels{
		"app.kubernetes.io/name":       "kividb",
		"app.kubernetes.io/managed-by": "kividb-operator",
		kividbv1alpha1.ClusterLabel:    instance,
	}
}

// deleteVolumes removes the instance's PersistentVolumeClaims once the
// database is gone: the KividbCluster deleted and its pods stopped. It returns
// a WaitFor error while any of them is still there, so Cleanup is called
// again, and nil once no claim is left.
func deleteVolumes(c *controller.Context) error {
	exists, err := c.Exists(&kividbv1alpha1.KividbCluster{}, c.Name())
	if err != nil {
		return err
	}
	if exists {
		return controller.WaitFor("the KividbCluster to be deleted before its volumes")
	}

	pods := &corev1.PodList{}
	if err := c.List(pods, clusterMemberLabels(c.Name())); err != nil {
		return err
	}
	if len(pods.Items) > 0 {
		return controller.WaitFor(fmt.Sprintf("the KiviDB pods to stop before their volumes are deleted (%d left)", len(pods.Items)))
	}

	pvcs := &corev1.PersistentVolumeClaimList{}
	if err := c.List(pvcs, clusterMemberLabels(c.Name())); err != nil {
		return err
	}
	if len(pvcs.Items) == 0 {
		return nil
	}
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		if pvc.DeletionTimestamp != nil {
			continue
		}
		if err := c.Delete(pvc); err != nil {
			return fmt.Errorf("delete volume %s: %w", pvc.Name, err)
		}
	}
	return controller.WaitFor(fmt.Sprintf("the volumes to be deleted (%d left)", len(pvcs.Items)))
}
