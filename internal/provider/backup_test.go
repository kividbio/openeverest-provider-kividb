package provider

import (
	"context"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	commonv1alpha1 "github.com/openeverest/openeverest/v2/api/common/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	s3class "github.com/openeverest/openeverest/v2/backupstorageclasses/s3"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

func testStorage() *backupv1alpha1.BackupStorage {
	return &backupv1alpha1.BackupStorage{
		ObjectMeta: metav1.ObjectMeta{Name: "s3", Namespace: testNamespace},
		Spec: backupv1alpha1.BackupStorageSpec{
			BackupStorageClassRef: commonv1alpha1.ObjectRef{Name: s3class.ClassName},
			Location: backupv1alpha1.BackupStorageLocation{
				ObjectStore: &backupv1alpha1.ObjectStoreLocation{Bucket: "backups"},
			},
			Authentication: commonv1alpha1.Authentication{
				Mode:                 s3class.AuthModeAccessKey,
				CredentialsSecretRef: &commonv1alpha1.SecretRef{Name: "s3-creds"},
			},
		},
	}
}

func TestSnapshotConfigSpec(t *testing.T) {
	params := s3class.Parameters{Region: "us-east-1", EndpointURL: "http://s3.example:8333", ForcePathStyle: true}

	// No schedule: the CronJob exists for on-demand backups but never fires,
	// and every backup is kept.
	spec, err := snapshotConfigSpec(testStorage(), &corev1alpha1.InstanceBackupStorage{}, "p/backups/ns/db/uid/s3", params, false)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Schedule != neverSchedule || spec.Retention != keepAllRetention || spec.Source != kividbv1alpha1.SnapshotSourceMaster {
		t.Errorf("schedule/retention/source: got %q %d %q", spec.Schedule, spec.Retention, spec.Source)
	}
	s3 := spec.S3
	if s3.Endpoint != params.EndpointURL || s3.Bucket != "backups" || s3.Region != "us-east-1" ||
		s3.PathPrefix != "p/backups/ns/db/uid/s3" || !s3.ForcePathStyle || s3.InsecureSkipTLSVerify {
		t.Errorf("s3: got %+v", s3)
	}
	if s3.CredentialsSecretRef.Name != "s3-creds" ||
		s3.CredentialsSecretRef.AccessKeyIDKey != "AWS_ACCESS_KEY_ID" ||
		s3.CredentialsSecretRef.SecretAccessKeyKey != "AWS_SECRET_ACCESS_KEY" {
		t.Errorf("credentials: got %+v", s3.CredentialsSecretRef)
	}

	// The enabled schedule and its count.
	entry := &corev1alpha1.InstanceBackupStorage{Schedules: []corev1alpha1.InstanceBackupSchedule{
		{Name: "off", Enabled: false, Cron: "1 1 * * *"},
		{Name: "hourly", Enabled: true, Cron: "0 * * * *", Retention: &corev1alpha1.BackupScheduleRetention{
			Type: corev1alpha1.BackupScheduleRetentionTypeCount, Count: ptr.To[int32](5),
		}},
	}}
	spec, err = snapshotConfigSpec(testStorage(), entry, "p", params, true)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Schedule != "0 * * * *" || spec.Retention != 5 || !spec.S3.InsecureSkipTLSVerify {
		t.Errorf("schedule: got %q %d skip=%v", spec.Schedule, spec.Retention, spec.S3.InsecureSkipTLSVerify)
	}

	// A time window cannot be expressed.
	entry.Schedules[1].Retention = &corev1alpha1.BackupScheduleRetention{Type: corev1alpha1.BackupScheduleRetentionTypeTime, Duration: "7d"}
	if _, err := snapshotConfigSpec(testStorage(), entry, "p", params, false); err == nil {
		t.Error("time retention: want an error")
	}

	// No credentials Secret.
	bs := testStorage()
	bs.Spec.Authentication.CredentialsSecretRef = nil
	if _, err := snapshotConfigSpec(bs, nil, "p", params, false); err == nil {
		t.Error("no credentials: want an error")
	}
}

func TestSnapshotStatus(t *testing.T) {
	snap := &kividbv1alpha1.KividbSnapshot{ObjectMeta: metav1.ObjectMeta{Name: "b1"}}
	if got := snapshotStatus(snap); got.State != backupv1alpha1.BackupStateRunning || got.OperatorBackupRef.Name != "b1" {
		t.Errorf("no phase: got %+v", got)
	}
	snap.Status = kividbv1alpha1.KividbSnapshotStatus{Phase: kividbv1alpha1.SnapshotSucceeded, SizeBytes: 2048, ObjectKey: "k"}
	got := snapshotStatus(snap)
	if got.State != backupv1alpha1.BackupStateSucceeded || got.Size == nil || *got.Size != "2.0 KiB" {
		t.Errorf("succeeded: got %+v", got)
	}
	for bytes, want := range map[int64]string{1: "1 B", 219: "219 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 5 << 20: "5.0 MiB", 5 << 30: "5.0 GiB", 3 << 40: "3.0 TiB", 3 << 50: "3072.0 TiB"} {
		if size := snapshotSize(bytes); size != want {
			t.Errorf("size of %d bytes: got %q, want %q", bytes, size, want)
		}
	}
	snap.Status = kividbv1alpha1.KividbSnapshotStatus{Phase: kividbv1alpha1.SnapshotFailed, Error: "no bucket"}
	if got := snapshotStatus(snap); got.State != backupv1alpha1.BackupStateFailed || got.Message != "no bucket" {
		t.Errorf("failed: got %+v", got)
	}
}

func TestSnapshotObjectKeys(t *testing.T) {
	snap := &kividbv1alpha1.KividbSnapshot{}
	if keys := snapshotObjectKeys(snap); len(keys) != 0 {
		t.Errorf("no key: got %v", keys)
	}
	snap.Status.ObjectKey = "p/ns.db/db-0-20261215T000000Z.tar.gz"
	if keys := snapshotObjectKeys(snap); len(keys) != 1 || keys[0] != snap.Status.ObjectKey {
		t.Errorf("replicated: got %v", keys)
	}
	snap.Status.ObjectKey = "p/ns.db/20261215T000000Z/manifest.json"
	snap.Status.Shards = []kividbv1alpha1.SnapshotShardStatus{{Index: 0}, {Index: 1}}
	if keys := snapshotObjectKeys(snap); len(keys) != 1 || keys[0] != "p/ns.db/20261215T000000Z/" {
		t.Errorf("sharded: want the run folder, got %v", keys)
	}
}

func TestBootstrapStatus(t *testing.T) {
	cl := &kividbv1alpha1.KividbCluster{ObjectMeta: metav1.ObjectMeta{Name: "db"}}
	if got := bootstrapStatus(cl); got.State != backupv1alpha1.RestoreStateFailed {
		t.Errorf("created without a snapshot: want Failed, got %+v", got)
	}
	cl.Spec.BootstrapFromSnapshot = &kividbv1alpha1.BootstrapFromSnapshotSpec{}
	if got := bootstrapStatus(cl); got.State != backupv1alpha1.RestoreStatePending {
		t.Errorf("no bootstrap status: want Pending, got %+v", got)
	}
	cl.Status.Bootstrap = &kividbv1alpha1.BootstrapStatus{Phase: kividbv1alpha1.BootstrapInProgress, Message: "restoring"}
	if got := bootstrapStatus(cl); got.State != backupv1alpha1.RestoreStateRunning {
		t.Errorf("in progress: got %+v", got)
	}
	cl.Status.Bootstrap = &kividbv1alpha1.BootstrapStatus{Phase: kividbv1alpha1.BootstrapFailed, Error: "no object"}
	if got := bootstrapStatus(cl); got.State != backupv1alpha1.RestoreStateFailed || got.Message != "no object" {
		t.Errorf("failed: got %+v", got)
	}
	cl.Status.Bootstrap = &kividbv1alpha1.BootstrapStatus{Phase: kividbv1alpha1.BootstrapCompleted, Completed: true}
	if got := bootstrapStatus(cl); got.State != backupv1alpha1.RestoreStateSucceeded {
		t.Errorf("completed: got %+v", got)
	}
}

func backupInstance(schedule bool) *corev1alpha1.Instance {
	in := instance("db", nil, "1Gi")
	in.Namespace = testNamespace
	in.Spec.ProviderRef.Name = common.ProviderName
	entry := corev1alpha1.InstanceBackupStorage{StorageRef: commonv1alpha1.ObjectRef{Name: "s3"}}
	if schedule {
		entry.Schedules = []corev1alpha1.InstanceBackupSchedule{{Name: "nightly", Enabled: true, Cron: "0 3 * * *"}}
	}
	in.Spec.Backup = &corev1alpha1.InstanceBackupSpec{
		Enabled:  true,
		ClassRef: commonv1alpha1.ObjectRef{Name: backupClassName},
		Storages: []corev1alpha1.InstanceBackupStorage{entry},
	}
	return in
}

func TestMirroredBackup(t *testing.T) {
	snap := &kividbv1alpha1.KividbSnapshot{
		ObjectMeta: metav1.ObjectMeta{Name: "db-backup-29400000", Namespace: testNamespace},
		Spec: kividbv1alpha1.KividbSnapshotSpec{
			ClusterRef:        corev1.LocalObjectReference{Name: "db"},
			SnapshotConfigRef: corev1.LocalObjectReference{Name: snapshotConfigName("db")},
		},
	}
	b := mirroredBackup(common.ProviderName, backupInstance(true), snap)
	if b == nil {
		t.Fatal("a scheduled run must be mirrored")
	}
	if b.Name != snap.Name || b.Spec.ScheduleName != "nightly" || b.Spec.StorageRef.Name != "s3" ||
		b.Spec.ClassRef.Name != backupClassName || b.Spec.Origin.InstanceRef.Name != "db" {
		t.Errorf("mirrored Backup: got %+v", b.Spec)
	}
	if mirroredBackup(common.ProviderName, backupInstance(false), snap) != nil {
		t.Error("without a schedule nothing is mirrored")
	}
	if mirroredBackup("other", backupInstance(true), snap) != nil {
		t.Error("another provider's Instance is not mirrored")
	}
	snap.Spec.SnapshotConfigRef.Name = "someone-elses"
	if mirroredBackup(common.ProviderName, backupInstance(true), snap) != nil {
		t.Error("a snapshot of another KividbSnapshotConfig is not mirrored")
	}
}

// backupScheme is the provider's real scheme (scheme_test.go), so a
// missing registration fails these tests as it fails the provider.
func backupScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	return runtimeScheme(t)
}

func testBackup(name string) *backupv1alpha1.Backup {
	return &backupv1alpha1.Backup{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, UID: "b-uid"},
		Spec: backupv1alpha1.BackupSpec{
			Origin:     backupv1alpha1.BackupOrigin{Type: backupv1alpha1.BackupOriginTypeInstance, InstanceRef: &commonv1alpha1.ObjectRef{Name: "db"}},
			ClassRef:   commonv1alpha1.ObjectRef{Name: backupClassName},
			StorageRef: commonv1alpha1.ObjectRef{Name: "s3"},
		},
	}
}

// TestSyncBackupStartsAJob: a Backup of a running cluster gets a Job made
// from the operator's CronJob, named after it and owned by it.
func TestSyncBackupStartsAJob(t *testing.T) {
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: "db-backup", Namespace: testNamespace},
		Spec: batchv1.CronJobSpec{JobTemplate: batchv1.JobTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app.kubernetes.io/name": "kividb-backup", kividbv1alpha1.ClusterLabel: "db"}},
			Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "backup-trigger", Image: "agent"}},
			}}},
		}},
	}
	cluster := &kividbv1alpha1.KividbCluster{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: testNamespace}}
	cluster.Status.Phase = kividbv1alpha1.PhaseRunning
	cluster.Status.Pods = []kividbv1alpha1.KividbPodStatus{{Name: "db-0", Role: kividbv1alpha1.RoleMaster, Ready: true}}
	backup := testBackup("nightly-1")
	cl := fake.NewClientBuilder().WithScheme(backupScheme(t)).WithObjects(cronJob, cluster, backup).Build()
	c := controller.NewContext(context.Background(), cl, backupInstance(false), common.ProviderName)
	p := New()

	got, err := p.SyncBackup(c, backup)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != backupv1alpha1.BackupStateRunning || got.OperatorBackupRef.Name != "nightly-1" {
		t.Errorf("first sync: got %+v", got)
	}
	job := &batchv1.Job{}
	if err := cl.Get(context.Background(), client.ObjectKey{Namespace: testNamespace, Name: "nightly-1"}, job); err != nil {
		t.Fatalf("the backup Job: %v", err)
	}
	if !metav1.IsControlledBy(job, backup) || job.Labels[kividbv1alpha1.ClusterLabel] != "db" ||
		job.Annotations["cronjob.kubernetes.io/instantiate"] != "manual" || job.Spec.Template.Spec.Containers[0].Name != "backup-trigger" {
		t.Errorf("the backup Job: got %+v", job.ObjectMeta)
	}

	// The operator records the run: the Backup adopts the record and
	// reports it.
	snap := &kividbv1alpha1.KividbSnapshot{
		ObjectMeta: metav1.ObjectMeta{Name: "nightly-1", Namespace: testNamespace},
		Status:     kividbv1alpha1.KividbSnapshotStatus{Phase: kividbv1alpha1.SnapshotSucceeded, ObjectKey: "k", SizeBytes: 10},
	}
	if err := cl.Create(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
	got, err = p.SyncBackup(c, backup)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != backupv1alpha1.BackupStateSucceeded {
		t.Errorf("after the run: got %+v", got)
	}
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(snap), snap); err != nil {
		t.Fatal(err)
	}
	if !metav1.IsControlledBy(snap, backup) {
		t.Error("the KividbSnapshot must be controlled by the Backup")
	}
}

func TestSyncBackupWaits(t *testing.T) {
	backup := testBackup("b1")
	cl := fake.NewClientBuilder().WithScheme(backupScheme(t)).WithObjects(backup).Build()

	// Backups off on the Instance.
	in := backupInstance(false)
	in.Spec.Backup.Enabled = false
	got, err := New().SyncBackup(controller.NewContext(context.Background(), cl, in, common.ProviderName), backup)
	if err != nil || got.State != backupv1alpha1.BackupStatePending || !strings.Contains(got.Message, "spec.backup.enabled") {
		t.Errorf("backups off: got %+v, %v", got, err)
	}

	// No CronJob yet.
	got, err = New().SyncBackup(controller.NewContext(context.Background(), cl, backupInstance(false), common.ProviderName), backup)
	if err != nil || got.State != backupv1alpha1.BackupStatePending || !strings.Contains(got.Message, "CronJob") {
		t.Errorf("no CronJob: got %+v, %v", got, err)
	}

	// A name too long for a Job.
	long := testBackup(strings.Repeat("b", 64))
	got, err = New().SyncBackup(controller.NewContext(context.Background(), cl, backupInstance(false), common.ProviderName), long)
	if err != nil || got.State != backupv1alpha1.BackupStateFailed {
		t.Errorf("long name: got %+v, %v", got, err)
	}
}

func TestSyncRestoreRefusesInPlace(t *testing.T) {
	cl := fake.NewClientBuilder().WithScheme(backupScheme(t)).Build()
	c := controller.NewContext(context.Background(), cl, backupInstance(false), common.ProviderName)
	restore := &backupv1alpha1.Restore{ObjectMeta: metav1.ObjectMeta{Name: "r1", Namespace: testNamespace}}
	got, err := New().SyncRestore(c, restore)
	if err != nil || got.State != backupv1alpha1.RestoreStateFailed || !strings.Contains(got.Message, "spec.dataSource") {
		t.Errorf("in-place restore: got %+v, %v", got, err)
	}
}

func TestValidateBackup(t *testing.T) {
	in := backupInstance(true)
	if errs := validateBackup(in); len(errs) != 0 {
		t.Errorf("one schedule: got %v", errs)
	}
	in.Spec.Backup.Storages[0].Schedules = append(in.Spec.Backup.Storages[0].Schedules,
		corev1alpha1.InstanceBackupSchedule{Name: "second", Enabled: true, Cron: "0 4 * * *",
			Retention: &corev1alpha1.BackupScheduleRetention{Type: corev1alpha1.BackupScheduleRetentionTypeTime, Duration: "7d"}})
	errs := validateBackup(in)
	if len(errs) != 2 {
		t.Fatalf("two enabled schedules, one with a time window: want 2 errors, got %v", errs)
	}

	in = backupInstance(false)
	in.Spec.DataSource = &backupv1alpha1.DataSource{Type: backupv1alpha1.DataSourceTypeBackup,
		Backup: &backupv1alpha1.DataSourceBackup{BackupRef: commonv1alpha1.ObjectRef{Name: "b1"}}}
	if errs := validateBackup(in); len(errs) != 0 {
		t.Errorf("replicated from a Backup: got %v", errs)
	}
	in.Spec.Topology = &corev1alpha1.TopologySpec{Type: common.TopologySharded}
	if errs := validateBackup(in); len(errs) != 1 || errs[0].Field != "spec.dataSource" {
		t.Errorf("sharded from a Backup: got %v", errs)
	}
}
