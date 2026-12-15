package provider

import (
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	s3class "github.com/openeverest/openeverest/v2/backupstorageclasses/s3"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition/backupclasses"
)

const (
	// backupClassName is the BackupClass this provider ships and executes
	// (definition/backupclasses/kividb-snapshot).
	backupClassName = "kividb-snapshot"

	// snapshotConfigSuffix is appended to the Instance name to form the
	// KividbSnapshotConfig that holds its backup destination and schedule.
	snapshotConfigSuffix = "-snapshots"

	// neverSchedule is the cron schedule of an Instance that has backups but
	// no enabled schedule: February 31st, a day that never comes. The
	// kividb-operator creates the backup CronJob only from a schedule, and
	// on-demand backups are Jobs made from that CronJob's template.
	neverSchedule = "0 0 31 2 *"

	// keepAllRetention is the operator retention used when a schedule sets
	// none (OpenEverest: keep every backup). The operator's own "keep all",
	// 0, cannot be written: the field is omitempty with a default of 7.
	keepAllRetention int32 = 1000
)

// snapshotConfigName returns the name of the Instance's KividbSnapshotConfig.
func snapshotConfigName(instance string) string { return instance + snapshotConfigSuffix }

// backupCronJobName is the name of the CronJob the kividb-operator creates
// for a cluster with a snapshotConfigRef (internal/controller/names.go).
func backupCronJobName(instance string) string { return instance + "-backup" }

// errNoCredentials: the operator's S3 client needs an access key pair.
var errNoCredentials = errors.New("the BackupStorage names no credentials Secret; the kividb-operator needs an access key pair")

// reconcileSnapshotConfig renders the Instance's backup storage as its
// KividbSnapshotConfig and returns the reference the KividbCluster carries:
// nil when backups are off or no storage is registered. An entry the runtime
// holds, or that cannot be rendered, keeps the config the cluster already
// has, as the runtime's hold rule asks.
func reconcileSnapshotConfig(c *controller.Context) (*corev1.LocalObjectReference, error) {
	in := c.Instance()
	if in.Spec.Backup == nil || !in.Spec.Backup.Enabled {
		return nil, nil
	}
	resolved, err := c.BackupStorages()
	if err != nil {
		return nil, err
	}
	if len(resolved) == 0 {
		return nil, nil
	}
	// The class allows one storage (limits.maxStorages: 1).
	s := resolved[0]
	ref := &corev1.LocalObjectReference{Name: snapshotConfigName(c.Name())}
	hold := func() (*corev1.LocalObjectReference, error) {
		exists, err := c.Exists(&kividbv1alpha1.KividbSnapshotConfig{}, ref.Name)
		if err != nil || !exists {
			return nil, err
		}
		return ref, nil
	}
	if !s.Apply() {
		return hold()
	}
	spec, err := snapshotConfigSpecFor(c, s.Storage, s.Entry, s.Path)
	if err != nil {
		c.RejectBackupStorage(s.Name(), err)
		return hold()
	}
	if err := c.Apply(&kividbv1alpha1.KividbSnapshotConfig{ObjectMeta: c.ObjectMeta(ref.Name), Spec: spec}); err != nil {
		return nil, err
	}
	return ref, nil
}

// snapshotConfigSpecFor reads the storage's parameters, credentials and TLS
// and builds the KividbSnapshotConfig spec. entry may be nil (no schedule).
func snapshotConfigSpecFor(
	c *controller.Context,
	bs *backupv1alpha1.BackupStorage,
	entry *corev1alpha1.InstanceBackupStorage,
	path string,
) (kividbv1alpha1.KividbSnapshotConfigSpec, error) {
	params, _, err := c.BackupStorageS3(bs)
	if err != nil {
		return kividbv1alpha1.KividbSnapshotConfigSpec{}, err
	}
	tls, err := c.BackupStorageTLS(bs, backupclasses.TLSSupport(backupClassName, s3class.ClassName))
	if err != nil {
		return kividbv1alpha1.KividbSnapshotConfigSpec{}, err
	}
	return snapshotConfigSpec(bs, entry, path, params, tls.InsecureSkipVerify)
}

// snapshotConfigSpec builds the KividbSnapshotConfig spec from resolved
// inputs. It reads nothing from the cluster. The schedule is the entry's
// enabled schedule (the class allows one per storage), else neverSchedule.
func snapshotConfigSpec(
	bs *backupv1alpha1.BackupStorage,
	entry *corev1alpha1.InstanceBackupStorage,
	path string,
	params s3class.Parameters,
	skipVerify bool,
) (kividbv1alpha1.KividbSnapshotConfigSpec, error) {
	ref := bs.Spec.Authentication.CredentialsSecretRef
	if ref == nil || ref.Name == "" {
		return kividbv1alpha1.KividbSnapshotConfigSpec{}, errNoCredentials
	}
	if bs.Spec.Location.ObjectStore == nil {
		return kividbv1alpha1.KividbSnapshotConfigSpec{}, fmt.Errorf("BackupStorage %q has no object store location", bs.Name)
	}
	schedule, retention, err := scheduleOf(entry)
	if err != nil {
		return kividbv1alpha1.KividbSnapshotConfigSpec{}, err
	}
	return kividbv1alpha1.KividbSnapshotConfigSpec{
		Schedule:  schedule,
		Retention: retention,
		Source:    kividbv1alpha1.SnapshotSourceMaster,
		S3: kividbv1alpha1.S3StorageSpec{
			Endpoint:              params.EndpointURL,
			Bucket:                bs.Spec.Location.ObjectStore.Bucket,
			Region:                params.Region,
			PathPrefix:            path,
			ForcePathStyle:        params.ForcePathStyle,
			InsecureSkipTLSVerify: skipVerify,
			CredentialsSecretRef: kividbv1alpha1.S3CredentialsSecretRef{
				Name:               ref.Name,
				AccessKeyIDKey:     s3class.KeyAWSAccessKeyID,
				SecretAccessKeyKey: s3class.KeyAWSSecretAccessKey,
			},
		},
	}, nil
}

// scheduleOf returns the cron schedule and retention of the entry's enabled
// schedule, or neverSchedule and keepAllRetention when it has none.
func scheduleOf(entry *corev1alpha1.InstanceBackupStorage) (string, int32, error) {
	if entry == nil {
		return neverSchedule, keepAllRetention, nil
	}
	for _, s := range entry.Schedules {
		if !s.Enabled {
			continue
		}
		retention := keepAllRetention
		if r := s.Retention; r != nil {
			if r.Type == corev1alpha1.BackupScheduleRetentionTypeTime {
				return "", 0, errTimeRetention
			}
			if r.Count != nil {
				retention = *r.Count
			}
		}
		return s.Cron, retention, nil
	}
	return neverSchedule, keepAllRetention, nil
}

// errTimeRetention: the operator keeps a number of backups, not a window.
var errTimeRetention = errors.New("kividb-operator keeps a number of backups (retention type count), not a time window (type time)")

// isShardedSnapshot reports whether the snapshot is a sharded cluster's run:
// its object key names the run's manifest and it lists the shards.
func isShardedSnapshot(snap *kividbv1alpha1.KividbSnapshot) bool {
	return len(snap.Status.Shards) > 0 || strings.HasSuffix(snap.Status.ObjectKey, "/manifest.json")
}

// errRestoreSharded is why a sharded backup cannot seed an Instance.
const errRestoreSharded = "kividb-operator 0.7.1 cannot restore a sharded cluster's backup: each shard's archive holds only that shard's slots"

// bootstrapSource returns spec.bootstrapFromSnapshot for the KividbCluster
// of an Instance created from a Backup (spec.dataSource), and whether the
// KividbCluster may be created now. The operator seeds a volume only when
// the cluster is created, so a cluster that exists keeps what it has, and a
// new one waits until the source snapshot can be named: created without it,
// it would stay empty for good.
func bootstrapSource(c *controller.Context, ds controller.DataSourceStatus) (*kividbv1alpha1.BootstrapFromSnapshotSpec, bool, error) {
	in := c.Instance()
	if in.Spec.DataSource == nil {
		return nil, true, nil
	}
	live := &kividbv1alpha1.KividbCluster{}
	exists, err := c.Exists(live, c.Name())
	if err != nil {
		return nil, false, err
	}
	if exists {
		return live.Spec.BootstrapFromSnapshot, true, nil
	}
	// The runtime has not created the seeding Restore: the source is not
	// usable yet, or never will be. Wait without creating the cluster.
	if ds.State != controller.DataSourceStateRestoring || ds.RestoreName == "" {
		return nil, false, nil
	}
	backup, snap, refusal, err := seedSnapshot(c, in.Spec.DataSource)
	if err != nil || refusal != "" || snap == nil {
		// SyncRestore reports the refusal on the seeding Restore.
		return nil, false, err
	}
	if err := ensureRestoreConfig(c, backup, snap); err != nil {
		return nil, false, err
	}
	return &kividbv1alpha1.BootstrapFromSnapshotSpec{
		SnapshotRef: corev1.LocalObjectReference{Name: snap.Name},
	}, true, nil
}

// seedSnapshot resolves the KividbSnapshot an Instance is seeded from. A
// non-empty refusal says why it can never seed one; a nil snapshot with no
// refusal means wait.
func seedSnapshot(c *controller.Context, ds *backupv1alpha1.DataSource) (*backupv1alpha1.Backup, *kividbv1alpha1.KividbSnapshot, string, error) {
	if ds.Type != backupv1alpha1.DataSourceTypeBackup || ds.Backup == nil {
		return nil, nil, "kividb-operator 0.7.1 restores whole snapshots only, not to a point in time", nil
	}
	backup := &backupv1alpha1.Backup{}
	if err := c.Get(backup, ds.Backup.BackupRef.Name); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, "", nil
		}
		return nil, nil, "", err
	}
	snapName := snapshotNameOf(backup)
	snap := &kividbv1alpha1.KividbSnapshot{}
	if err := c.Get(snap, snapName); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, fmt.Sprintf("the kividb-operator's record of Backup %q (KividbSnapshot %q) is gone", backup.Name, snapName), nil
		}
		return nil, nil, "", err
	}
	if isShardedSnapshot(snap) {
		return nil, nil, errRestoreSharded, nil
	}
	if snap.Status.Phase != kividbv1alpha1.SnapshotSucceeded || snap.Status.ObjectKey == "" {
		return nil, nil, fmt.Sprintf("KividbSnapshot %q of Backup %q has not succeeded", snapName, backup.Name), nil
	}
	return backup, snap, "", nil
}

// ensureRestoreConfig makes sure the KividbSnapshotConfig the snapshot names
// exists: the operator's restore Job reads the bucket and credentials from
// it. It is gone when the source Instance was deleted (it was owned by
// it); it is then made again from the Backup's storage, owned by the Instance
// being seeded. Only the S3 settings matter to a restore; no cluster
// references it, so it schedules nothing.
func ensureRestoreConfig(c *controller.Context, backup *backupv1alpha1.Backup, snap *kividbv1alpha1.KividbSnapshot) error {
	name := snap.Spec.SnapshotConfigRef.Name
	exists, err := c.Exists(&kividbv1alpha1.KividbSnapshotConfig{}, name)
	if err != nil || exists {
		return err
	}
	bs, err := c.BackupStorage(backup.Spec.StorageRef.Name)
	if err != nil {
		return err
	}
	spec, err := snapshotConfigSpecFor(c, bs, nil, backup.Status.Path)
	if err != nil {
		return err
	}
	return c.Apply(&kividbv1alpha1.KividbSnapshotConfig{ObjectMeta: c.ObjectMeta(name), Spec: spec})
}

// snapshotNameOf returns the KividbSnapshot a Backup stands for: the one
// recorded in its status, else the one named like the Backup (the backup
// Job, and so its KividbSnapshot, carries the Backup's name).
func snapshotNameOf(backup *backupv1alpha1.Backup) string {
	if ref := backup.Status.OperatorBackupRef; ref != nil && ref.Name != "" {
		return ref.Name
	}
	return backup.Name
}
