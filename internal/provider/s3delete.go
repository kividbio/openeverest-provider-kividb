package provider

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	s3class "github.com/openeverest/openeverest/v2/backupstorageclasses/s3"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition/backupclasses"
)

// s3Timeout bounds the calls that delete a backup's objects.
const s3Timeout = 60 * time.Second

// deleteSnapshotObjects deletes a backup's objects from the bucket of the
// Backup's storage and returns how many it deleted. The kividb-operator
// deletes objects only through its retention, so a Backup deleted with
// deletionPolicy Delete has its data removed here. A replicated cluster's
// backup is one object; a sharded cluster's is a run folder (one object per
// shard and manifest.json), deleted whole.
//
// A storage that is gone, or whose credentials are, leaves the data where it
// is (logged): the Backup can still be deleted.
func deleteSnapshotObjects(c *controller.Context, backup *backupv1alpha1.Backup, snap *kividbv1alpha1.KividbSnapshot) (int, error) {
	l := log.FromContext(c.Context())
	bs, err := c.BackupStorage(backup.Spec.StorageRef.Name)
	if err != nil {
		if apierrors.IsNotFound(errors.Unwrap(err)) || apierrors.IsNotFound(err) {
			l.Info("The Backup's storage is gone; its objects stay in the bucket", "backup", backup.Name, "storage", backup.Spec.StorageRef.Name)
			return 0, nil
		}
		return 0, err
	}
	params, creds, err := c.BackupStorageS3(bs)
	if err != nil {
		l.Info("The Backup's storage cannot be read; its objects stay in the bucket", "backup", backup.Name, "error", err.Error())
		return 0, nil
	}
	tlsCfg, err := c.BackupStorageTLS(bs, backupclasses.TLSSupport(backupClassName, s3class.ClassName))
	if err != nil {
		return 0, err
	}
	if bs.Spec.Location.ObjectStore == nil {
		return 0, nil
	}
	client := newS3Client(params, creds, tlsCfg.InsecureSkipVerify)
	ctx, cancel := context.WithTimeout(c.Context(), s3Timeout)
	defer cancel()
	return deleteObjects(ctx, client, bs.Spec.Location.ObjectStore.Bucket, snapshotObjectKeys(snap))
}

// snapshotObjectKeys returns what to delete: the object of a replicated
// cluster's backup, or the run folder (a prefix ending in "/") of a sharded
// cluster's, whose object key is the run's manifest.json.
func snapshotObjectKeys(snap *kividbv1alpha1.KividbSnapshot) []string {
	key := snap.Status.ObjectKey
	if key == "" {
		return nil
	}
	if isShardedSnapshot(snap) && path.Base(key) == "manifest.json" {
		return []string{path.Dir(key) + "/"}
	}
	return []string{key}
}

// s3API is the part of the S3 client deleteObjects uses.
type s3API interface {
	DeleteObject(context.Context, *s3.DeleteObjectInput, ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	ListObjectsV2(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
}

// deleteObjects deletes each key; a key ending in "/" is a folder, and every
// object under it is deleted. Objects already gone count as deleted.
func deleteObjects(ctx context.Context, api s3API, bucket string, keys []string) (int, error) {
	deleted := 0
	for _, key := range keys {
		if !strings.HasSuffix(key, "/") {
			if _, err := api.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}); err != nil {
				return deleted, fmt.Errorf("delete s3://%s/%s: %w", bucket, key, err)
			}
			deleted++
			continue
		}
		var token *string
		for {
			out, err := api.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(key), ContinuationToken: token})
			if err != nil {
				return deleted, fmt.Errorf("list s3://%s/%s: %w", bucket, key, err)
			}
			for _, o := range out.Contents {
				if _, err := api.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: o.Key}); err != nil {
					return deleted, fmt.Errorf("delete s3://%s/%s: %w", bucket, aws.ToString(o.Key), err)
				}
				deleted++
			}
			if !aws.ToBool(out.IsTruncated) || out.NextContinuationToken == nil {
				break
			}
			token = out.NextContinuationToken
		}
	}
	return deleted, nil
}

// newS3Client builds a client for the storage's endpoint, as the operator's
// agent reaches it.
func newS3Client(params s3class.Parameters, creds s3class.Credentials, skipVerify bool) *s3.Client {
	httpClient := &http.Client{Timeout: s3Timeout}
	if skipVerify {
		httpClient.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the BackupStorage asks for it (spec.tls.insecureSkipVerify)
		}
	}
	return s3.New(s3.Options{
		Region:       params.Region,
		BaseEndpoint: aws.String(params.EndpointURL),
		UsePathStyle: params.ForcePathStyle,
		Credentials:  credentials.NewStaticCredentialsProvider(creds.AccessKeyID, creds.SecretAccessKey, ""),
		HTTPClient:   httpClient,
	})
}
