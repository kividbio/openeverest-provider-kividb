package provider

import (
	batchv1 "k8s.io/api/batch/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition"
	"github.com/kividbio/openeverest-provider-kividb/definition/backupclasses"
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
	p := &Provider{
		BaseProvider: controller.BaseProvider{
			ProviderName: common.ProviderName,
			SchemeFuncs: []func(*runtime.Scheme) error{
				kividbv1alpha1.AddToScheme,
				// Backups run as Jobs made from the operator's CronJob.
				batchv1.AddToScheme,
				// A volume grows only where its StorageClass allows it.
				storagev1.AddToScheme,
			},
			WatchConfigs: []controller.WatchConfig{
				// Status() reads the KividbCluster, so its changes must
				// reconcile the Instance.
				controller.WatchOwned(&kividbv1alpha1.KividbCluster{}),
				// The master Service's NodePort or load-balancer address
				// goes into the connection details.
				clusterServiceWatch(),
				// A volume that finishes growing ends StorageResizing.
				clusterVolumeWatch(),
			},
		},
	}
	// The provider claims and executes the BackupClass it ships
	// (definition/backupclasses).
	p.SetShippedBackupClasses(backupclasses.Shipped())
	return p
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

	// An Instance created from a Backup (spec.dataSource): the runtime makes
	// the seeding Restore once the source is usable, and the cluster is
	// created only then, with the snapshot to restore.
	ds, err := c.ReconcileDataSource()
	if err != nil {
		return err
	}
	bootstrap, create, err := bootstrapSource(c, ds)
	if err != nil {
		return err
	}
	if !create {
		l.Info("Waiting for the backup to restore before creating the cluster", "reason", ds.Reason)
		return nil
	}

	spec, err := buildClusterSpec(c)
	if err != nil {
		return err
	}
	spec.BootstrapFromSnapshot = bootstrap
	// The redis_exporter sidecar runs while monitoring asks for metrics.
	if spec.Monitoring.Enabled, err = exporterRequired(c); err != nil {
		return err
	}
	if err := ensureTLSSecret(c); err != nil {
		return err
	}
	if spec.ConfigRef, err = reconcileEngineConfig(c); err != nil {
		return err
	}
	if spec.SnapshotConfigRef, err = reconcileSnapshotConfig(c); err != nil {
		return err
	}
	if err := c.Apply(&kividbv1alpha1.KividbCluster{
		ObjectMeta: c.ObjectMeta(c.Name()),
		Spec:       spec,
	}); err != nil {
		return err
	}
	// kividb-operator 0.7.2 does not grow volumes (the StatefulSet's claim
	// templates are immutable), so the provider asks the claims for the size.
	return growVolumes(c)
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
