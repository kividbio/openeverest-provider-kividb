// Package kividbsnapshot contains the parameter types of the kividb-snapshot
// BackupClass, converted to OpenAPI schemas by provider-sdk generate.
//
// +k8s:openapi-gen=true
package kividbsnapshot

// KividbSnapshotBackupParameters are the parameters of one backup
// (Backup.spec.parameters and a schedule's parameters). kividb-operator 0.7.2
// takes none per backup: where a backup is taken from (the master) and its
// timeout belong to the instance's KividbSnapshotConfig.
type KividbSnapshotBackupParameters struct{}

// KividbSnapshotRestoreParameters are the parameters of a restore
// (Restore.spec.parameters). kividb-operator 0.7.2 takes none.
type KividbSnapshotRestoreParameters struct{}
