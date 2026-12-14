package provider

import (
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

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
// Persistent volume claims are the operator's to manage (StatefulSet
// volumeClaimTemplates); whether they are kept on delete is the operator's
// behaviour and is NOT YET VERIFIED here.
func (p *Provider) Cleanup(c *controller.Context) error {
	l := log.FromContext(c.Context())
	l.Info("Cleaning up instance", "name", c.Name())

	return c.Delete(&kividbv1alpha1.KividbCluster{ObjectMeta: c.ObjectMeta(c.Name())})
}
