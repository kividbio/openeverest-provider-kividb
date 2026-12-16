package provider

import (
	"context"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	commonv1alpha1 "github.com/openeverest/openeverest/v2/api/common/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"
)

// RBAC the runtime needs to run backups and to claim the BackupClass the
// provider ships.
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backups/finalizers,verbs=update
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backupclasses;backupstorageclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backupclasses/status,verbs=patch
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=backupstorages,verbs=get;list;watch
// The runtime creates the seeding Restore of an Instance made from a Backup
// and deletes it with the Instance.
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=restores,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=restores/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=backup.openeverest.io,resources=restores/finalizers,verbs=update
// The kividb-operator's backup resources: the destination and schedule
// (KividbSnapshotConfig), the record of each run (KividbSnapshot), the
// CronJob the operator makes and the Jobs made from it.
// +kubebuilder:rbac:groups=kividb.io,resources=kividbsnapshotconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kividb.io,resources=kividbsnapshots,verbs=get;list;watch;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;delete

var (
	_ controller.BackupProvider = (*Provider)(nil)
	_ controller.BackupWatcher  = (*Provider)(nil)
	_ controller.BackupMirror   = (*Provider)(nil)
)

// maxJobNameLength bounds a Backup's name: the backup Job, and so the
// operator's KividbSnapshot, carry it, and a Job's name goes into a label.
const maxJobNameLength = 63

// SyncBackup runs one backup: a Job made from the template of the backup
// CronJob the kividb-operator keeps for the cluster (what `kubectl create job
// --from=cronjob/<name>-backup` does), named after the Backup. The operator
// records the run as a KividbSnapshot of the Job's name, which this reports
// back. A Backup mirrored from a scheduled run finds its KividbSnapshot and
// only reports it.
func (p *Provider) SyncBackup(c *controller.Context, backup *backupv1alpha1.Backup) (controller.BackupExecutionStatus, error) {
	if len(backup.Name) > maxJobNameLength {
		return controller.BackupExecutionStatus{
			State:   backupv1alpha1.BackupStateFailed,
			Message: fmt.Sprintf("the Backup name is used as the backup Job's name, which is at most %d characters", maxJobNameLength),
		}, nil
	}

	snap := &kividbv1alpha1.KividbSnapshot{}
	found, err := c.Exists(snap, backup.Name)
	if err != nil {
		return controller.BackupExecutionStatus{}, err
	}
	if found {
		if err := adoptSnapshot(c, backup, snap); err != nil {
			return controller.BackupExecutionStatus{}, err
		}
		return snapshotStatus(snap), nil
	}
	// Finished, and its record is gone: report what was known.
	if backup.Status.OperatorBackupRef != nil &&
		(backup.Status.State == backupv1alpha1.BackupStateSucceeded || backup.Status.State == backupv1alpha1.BackupStateFailed) {
		return controller.BackupExecutionStatus{
			OperatorBackupRef: backup.Status.OperatorBackupRef,
			State:             backup.Status.State,
			Message:           backup.Status.Message,
			StartedAt:         backup.Status.StartedAt,
			CompletedAt:       backup.Status.CompletedAt,
			Size:              backup.Status.Size,
		}, nil
	}

	job := &batchv1.Job{}
	jobExists, err := c.Exists(job, backup.Name)
	if err != nil {
		return controller.BackupExecutionStatus{}, err
	}
	if jobExists {
		return controller.BackupExecutionStatus{
			State:             backupv1alpha1.BackupStateRunning,
			Message:           "The backup Job is running",
			OperatorBackupRef: snapshotRef(backup.Name),
		}, nil
	}

	if pending := backupBlocker(c, backup); pending != "" {
		return controller.BackupExecutionStatus{State: backupv1alpha1.BackupStatePending, Message: pending}, nil
	}
	cronJob := &batchv1.CronJob{}
	if err := c.Get(cronJob, backupCronJobName(c.Name())); err != nil {
		if apierrors.IsNotFound(err) {
			return controller.BackupExecutionStatus{
				State:   backupv1alpha1.BackupStatePending,
				Message: "Waiting for the kividb-operator to create the backup CronJob",
			}, nil
		}
		return controller.BackupExecutionStatus{}, err
	}
	cluster := &kividbv1alpha1.KividbCluster{}
	if err := c.Get(cluster, c.Name()); err != nil {
		return controller.BackupExecutionStatus{}, client.IgnoreNotFound(err)
	}
	if !clusterServing(cluster) {
		return controller.BackupExecutionStatus{
			State:   backupv1alpha1.BackupStatePending,
			Message: "Waiting for the cluster to be running with a ready master",
		}, nil
	}

	job = backupJob(backup, cronJob)
	if err := controllerutil.SetControllerReference(backup, job, c.Client().Scheme()); err != nil {
		return controller.BackupExecutionStatus{}, err
	}
	if err := c.Client().Create(c.Context(), job); err != nil && !apierrors.IsAlreadyExists(err) {
		return controller.BackupExecutionStatus{}, fmt.Errorf("create backup Job: %w", err)
	}
	log.FromContext(c.Context()).Info("Started backup Job", "backup", backup.Name)
	return controller.BackupExecutionStatus{
		State:             backupv1alpha1.BackupStateRunning,
		Message:           "The backup Job started",
		OperatorBackupRef: snapshotRef(backup.Name),
	}, nil
}

// backupBlocker says why the Instance cannot take the backup yet, or "".
func backupBlocker(c *controller.Context, backup *backupv1alpha1.Backup) string {
	in := c.Instance()
	if in.Spec.Backup == nil || !in.Spec.Backup.Enabled {
		return "Backups are not enabled on the Instance (spec.backup.enabled)"
	}
	for _, s := range in.Spec.Backup.Storages {
		if s.StorageRef.Name == backup.Spec.StorageRef.Name {
			return ""
		}
	}
	return fmt.Sprintf("The Instance does not register BackupStorage %q in spec.backup.storages", backup.Spec.StorageRef.Name)
}

// clusterServing reports whether a backup can run now: the operator runs
// the cluster and a ready pod holds the master role (each shard's, in a
// sharded cluster: cluster_state ok).
func clusterServing(cluster *kividbv1alpha1.KividbCluster) bool {
	if cluster.Status.Phase != kividbv1alpha1.PhaseRunning {
		return false
	}
	return observe(cluster, 0).Available == controller.Available
}

// backupJob is the Job of one backup: the CronJob's job template, named
// after the Backup, marked as made by hand as kubectl does.
func backupJob(backup *backupv1alpha1.Backup, cronJob *batchv1.CronJob) *batchv1.Job {
	labels := map[string]string{}
	for k, v := range cronJob.Spec.JobTemplate.Labels {
		labels[k] = v
	}
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        backup.Name,
			Namespace:   backup.Namespace,
			Labels:      labels,
			Annotations: map[string]string{"cronjob.kubernetes.io/instantiate": "manual"},
		},
		Spec: *cronJob.Spec.JobTemplate.Spec.DeepCopy(),
	}
}

// adoptSnapshot makes the Backup the KividbSnapshot's controller, so the
// runtime's Backup reconciler hears of its status changes (BackupWatches).
// The operator does not own its snapshots and keeps owner references it
// did not set.
func adoptSnapshot(c *controller.Context, backup *backupv1alpha1.Backup, snap *kividbv1alpha1.KividbSnapshot) error {
	if metav1.IsControlledBy(snap, backup) {
		return nil
	}
	if owner := metav1.GetControllerOf(snap); owner != nil {
		return nil
	}
	patch := client.MergeFrom(snap.DeepCopy())
	if err := controllerutil.SetControllerReference(backup, snap, c.Client().Scheme()); err != nil {
		return err
	}
	return c.Client().Patch(c.Context(), snap, patch)
}

// snapshotRef points at the operator's record of a backup.
func snapshotRef(name string) *commonv1alpha1.TypedObjectRef {
	return &commonv1alpha1.TypedObjectRef{
		Group: kividbv1alpha1.GroupVersion.Group,
		Kind:  "KividbSnapshot",
		Name:  name,
	}
}

// snapshotStatus maps a KividbSnapshot onto the Backup's state.
func snapshotStatus(snap *kividbv1alpha1.KividbSnapshot) controller.BackupExecutionStatus {
	out := controller.BackupExecutionStatus{
		OperatorBackupRef: snapshotRef(snap.Name),
		StartedAt:         snap.Status.StartTime,
	}
	switch snap.Status.Phase {
	case kividbv1alpha1.SnapshotSucceeded:
		out.State = backupv1alpha1.BackupStateSucceeded
		out.CompletedAt = snap.Status.CompletionTime
		if snap.Status.SizeBytes > 0 {
			size := snapshotSize(snap.Status.SizeBytes)
			out.Size = &size
		}
		out.Message = "Stored at " + snap.Status.ObjectKey
	case kividbv1alpha1.SnapshotFailed:
		out.State = backupv1alpha1.BackupStateFailed
		out.CompletedAt = snap.Status.CompletionTime
		out.Message = snap.Status.Error
	default:
		out.State = backupv1alpha1.BackupStateRunning
		out.Message = "The backup is running"
	}
	return out
}

// snapshotSize writes a byte count the way a person reads it: "219 B",
// "1.5 KiB", "2.3 GiB". The Backups list shows this text as it is.
func snapshotSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	value, unit := float64(bytes), ""
	for _, next := range []string{"KiB", "MiB", "GiB", "TiB"} {
		value, unit = value/1024, next
		if value < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", value, unit)
}

// CleanupBackup deletes the backup Job and the KividbSnapshot. With the
// Backup's deletionPolicy Delete (the default) it deletes the backup's
// objects in the bucket first; with Retain they stay.
func (p *Provider) CleanupBackup(c *controller.Context, backup *backupv1alpha1.Backup) (bool, error) {
	l := log.FromContext(c.Context())
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: backup.Name, Namespace: backup.Namespace}}
	if err := c.Client().Delete(c.Context(), job, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
		return false, err
	}
	snap := &kividbv1alpha1.KividbSnapshot{}
	found, err := c.Exists(snap, snapshotNameOf(backup))
	if err != nil {
		return false, err
	}
	if !found {
		return true, nil
	}
	if !c.ShouldRetainBackupData(backup) && snap.Status.ObjectKey != "" {
		deleted, err := deleteSnapshotObjects(c, backup, snap)
		if err != nil {
			return false, fmt.Errorf("delete the backup's objects: %w", err)
		}
		l.Info("Deleted the backup's objects", "backup", backup.Name, "objects", deleted)
	}
	if err := c.Delete(snap); err != nil {
		return false, err
	}
	return true, nil
}

// SyncRestore reports the seeding of a new Instance from a Backup
// (spec.dataSource): the runtime's Restore named <instance>-datasource. The
// kividb-operator restores only into a cluster it is creating
// (spec.bootstrapFromSnapshot, set by Sync), so any other Restore, into an
// Instance that already runs, fails with a message saying so.
func (p *Provider) SyncRestore(c *controller.Context, restore *backupv1alpha1.Restore) (controller.RestoreExecutionStatus, error) {
	in := c.Instance()
	if restore.Name != in.Name+controller.DataSourceRestoreNameSuffix || in.Spec.DataSource == nil {
		return controller.RestoreExecutionStatus{
			State: backupv1alpha1.RestoreStateFailed,
			Message: "kividb-operator 0.7.2 cannot restore into a running instance; " +
				"create a new Instance with spec.dataSource naming the Backup",
		}, nil
	}
	if isSharded(in) {
		return controller.RestoreExecutionStatus{State: backupv1alpha1.RestoreStateFailed, Message: errRestoreSharded}, nil
	}
	_, snap, refusal, err := seedSnapshot(c, in.Spec.DataSource)
	if err != nil {
		return controller.RestoreExecutionStatus{}, err
	}

	cluster := &kividbv1alpha1.KividbCluster{}
	if err := c.Get(cluster, c.Name()); err != nil {
		if !apierrors.IsNotFound(err) {
			return controller.RestoreExecutionStatus{}, err
		}
		if refusal != "" {
			return controller.RestoreExecutionStatus{State: backupv1alpha1.RestoreStateFailed, Message: refusal}, nil
		}
		msg := "Waiting for the KividbCluster to be created from the snapshot"
		if snap == nil {
			msg = "Waiting for the source Backup"
		}
		return controller.RestoreExecutionStatus{State: backupv1alpha1.RestoreStatePending, Message: msg}, nil
	}
	return bootstrapStatus(cluster), nil
}

// bootstrapStatus maps the KividbCluster's bootstrap onto the Restore.
func bootstrapStatus(cluster *kividbv1alpha1.KividbCluster) controller.RestoreExecutionStatus {
	out := controller.RestoreExecutionStatus{
		OperatorRestoreRef: &commonv1alpha1.TypedObjectRef{
			Group: kividbv1alpha1.GroupVersion.Group,
			Kind:  "KividbCluster",
			Name:  cluster.Name,
		},
		StartedAt: &cluster.CreationTimestamp,
	}
	if cluster.Spec.BootstrapFromSnapshot == nil {
		out.State = backupv1alpha1.RestoreStateFailed
		out.Message = "The KividbCluster was created without a snapshot to restore; kividb-operator restores only when it creates a cluster"
		return out
	}
	b := cluster.Status.Bootstrap
	switch {
	case b == nil:
		out.State = backupv1alpha1.RestoreStatePending
		out.Message = "Waiting for the kividb-operator to start the restore"
	case b.Phase == kividbv1alpha1.BootstrapCompleted || b.Completed:
		out.State = backupv1alpha1.RestoreStateSucceeded
		out.CompletedAt = b.CompletionTime
		out.Message = b.Message
	case b.Phase == kividbv1alpha1.BootstrapFailed:
		out.State = backupv1alpha1.RestoreStateFailed
		out.Message = joinMessage(b.Error, b.Message)
	default:
		out.State = backupv1alpha1.RestoreStateRunning
		out.Message = b.Message
	}
	return out
}

func joinMessage(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + ": " + b
}

// CleanupRestore has nothing to delete: the restore is part of the cluster.
func (p *Provider) CleanupRestore(_ *controller.Context, _ *backupv1alpha1.Restore) (bool, error) {
	return true, nil
}

// BackupWatches routes changes of the backup Job and of the KividbSnapshot
// the Backup controls to the Backup.
func (p *Provider) BackupWatches() []controller.WatchConfig {
	return []controller.WatchConfig{
		controller.WatchOwned(&batchv1.Job{}),
		controller.WatchOwned(&kividbv1alpha1.KividbSnapshot{}),
	}
}

// OperatorBackupType: scheduled runs appear as KividbSnapshots.
func (p *Provider) OperatorBackupType() client.Object {
	return &kividbv1alpha1.KividbSnapshot{}
}

// Mirror turns a KividbSnapshot of a scheduled run into a Backup of the
// same name. An on-demand run's snapshot already has its Backup (same name),
// which the runtime treats as done. Snapshots of clusters that are not this
// provider's Instances, or whose Instance has no backups, are skipped.
func (p *Provider) Mirror(ctx context.Context, c client.Client, obj client.Object) (*backupv1alpha1.Backup, error) {
	snap, ok := obj.(*kividbv1alpha1.KividbSnapshot)
	if !ok || snap.DeletionTimestamp != nil || metav1.GetControllerOf(snap) != nil {
		return nil, nil
	}
	in := &corev1alpha1.Instance{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: snap.Namespace, Name: snap.Spec.ClusterRef.Name}, in); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return mirroredBackup(p.Name(), in, snap), nil
}

// mirroredBackup builds the Backup for a scheduled run's snapshot, or nil.
func mirroredBackup(provider string, in *corev1alpha1.Instance, snap *kividbv1alpha1.KividbSnapshot) *backupv1alpha1.Backup {
	if in.Spec.ProviderRef.Name != provider || in.Spec.Backup == nil || in.Spec.Backup.ClassRef.Name == "" ||
		len(in.Spec.Backup.Storages) == 0 || snap.Spec.SnapshotConfigRef.Name != snapshotConfigName(in.Name) {
		return nil
	}
	storage := in.Spec.Backup.Storages[0]
	schedule := ""
	for _, s := range storage.Schedules {
		if s.Enabled {
			schedule = s.Name
			break
		}
	}
	if schedule == "" {
		// No schedule: the run was made by hand from the CronJob, not
		// through a Backup. It is not mirrored.
		return nil
	}
	return &backupv1alpha1.Backup{
		ObjectMeta: metav1.ObjectMeta{Name: snap.Name, Namespace: snap.Namespace},
		Spec: backupv1alpha1.BackupSpec{
			Origin: backupv1alpha1.BackupOrigin{
				Type:        backupv1alpha1.BackupOriginTypeInstance,
				InstanceRef: &commonv1alpha1.ObjectRef{Name: in.Name},
			},
			ClassRef:     commonv1alpha1.ObjectRef{Name: in.Spec.Backup.ClassRef.Name},
			StorageRef:   commonv1alpha1.ObjectRef{Name: storage.StorageRef.Name},
			ScheduleName: schedule,
		},
	}
}
