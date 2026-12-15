package provider

import (
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition"
	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// Compile-time check that Provider implements the required interface.
var _ controller.ProviderInterface = (*Provider)(nil)

// Provider implements controller.ProviderInterface for KiviDB, by creating
// the resources of the kividb-operator (kividb.io/v1alpha1).
type Provider struct {
	controller.BaseProvider
}

// New creates a new Provider instance.
func New() *Provider {
	return &Provider{
		BaseProvider: controller.BaseProvider{
			ProviderName: common.ProviderName,
			SchemeFuncs: []func(*runtime.Scheme) error{
				kividbv1alpha1.AddToScheme,
			},
			WatchConfigs: []controller.WatchConfig{
				// Status() reads the KividbCluster, so its changes must
				// reconcile the Instance.
				controller.WatchOwned(&kividbv1alpha1.KividbCluster{}),
			},
		},
	}
}

// Sync creates or updates the KividbCluster (and the Secret and
// KividbAclConfig it references) from the Instance spec. It is idempotent.
func (p *Provider) Sync(c *controller.Context) error {
	l := log.FromContext(c.Context())
	l.Info("Syncing instance", "name", c.Name())

	// The cluster references the ACL config, which references the password
	// Secret, so they must exist first: a missing reference is an error the
	// operator reports instead of silently using defaults.
	if err := ensureAuth(c); err != nil {
		return err
	}

	spec, err := buildClusterSpec(c)
	if err != nil {
		return err
	}
	return c.Apply(&kividbv1alpha1.KividbCluster{
		ObjectMeta: c.ObjectMeta(c.Name()),
		Spec:       spec,
	})
}

// Cleanup deletes the KividbCluster. The KividbAclConfig and the password
// Secret carry an owner reference to the Instance and are garbage collected.
//
// The volumes (the PersistentVolumeClaims of the operator's StatefulSets) are
// kept unless spec.parameters.volumesOnDelete is Delete: then Cleanup waits
// for the KividbCluster and its pods to be gone and deletes them. Kept
// volumes are picked up, data included, by an Instance created later with the
// same name in the same namespace.
func (p *Provider) Cleanup(c *controller.Context) error {
	l := log.FromContext(c.Context())
	policy := volumesOnDelete(c.Instance())
	l.Info("Cleaning up instance", "name", c.Name(), "volumesOnDelete", policy)

	if err := c.Delete(&kividbv1alpha1.KividbCluster{ObjectMeta: c.ObjectMeta(c.Name())}); err != nil {
		return err
	}
	if policy != definition.VolumesDelete {
		return nil
	}
	return deleteVolumes(c)
}
