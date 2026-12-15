package provider

import (
	"k8s.io/apimachinery/pkg/util/validation/field"

	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
)

// validateBackup checks spec.backup and spec.dataSource against what
// kividb-operator 0.7.1 can do. The runtime already enforces the class's
// limits (one storage, one schedule per storage, no PITR).
func validateBackup(in *corev1alpha1.Instance) field.ErrorList {
	var errs field.ErrorList
	if b := in.Spec.Backup; b != nil {
		storagesPath := field.NewPath("spec", "backup", "storages")
		for i, s := range b.Storages {
			enabled := 0
			for j, sch := range s.Schedules {
				schPath := storagesPath.Index(i).Child("schedules").Index(j)
				if sch.Enabled {
					enabled++
				}
				if sch.Retention != nil && sch.Retention.Type == corev1alpha1.BackupScheduleRetentionTypeTime {
					errs = append(errs, field.Invalid(schPath.Child("retention", "type"), sch.Retention.Type,
						"kividb-operator keeps a number of backups; use type count, a time window is not supported"))
				}
			}
			if enabled > 1 {
				errs = append(errs, field.Invalid(storagesPath.Index(i).Child("schedules"), enabled,
					"kividb-operator runs one backup schedule per instance; enable at most one"))
			}
		}
	}
	if ds := in.Spec.DataSource; ds != nil {
		dsPath := field.NewPath("spec", "dataSource")
		if ds.Type == backupv1alpha1.DataSourceTypePointInTime {
			errs = append(errs, field.NotSupported(dsPath.Child("type"), ds.Type,
				[]string{string(backupv1alpha1.DataSourceTypeBackup)}))
		}
		if isSharded(in) {
			errs = append(errs, field.Forbidden(dsPath,
				"kividb-operator 0.7.1 cannot restore a backup into a sharded cluster; create a replicated Instance from it"))
		}
	}
	return errs
}
