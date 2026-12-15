# End-to-end suites

The suites run the provider against a real cluster with
[chainsaw](https://kyverno.github.io/chainsaw/): OpenEverest, the provider
chart and the real kividb-operator installed, engine pods scheduled and
started. Nothing is simulated: the steps write and read data through the
Services with the generated password.

| Suite | Covers |
|---|---|
| `core` | replicated Instance: create and readiness, the operator resources it maps to, the connection Secret's contents, SET/GET through the master Service with the password (and NOAUTH without it, the URI, the replicas Service), backups to S3 (an on-demand Backup, a new Instance seeded from it with the right keys, an in-place Restore refused, Backup deletion with `deletionPolicy` Delete and Retain checked in the bucket, a scheduled run mirrored as a Backup), replica scale 1 -> 2, version change 1.2.1 -> 1.2.2 with the data kept, the `full` build with TLS (rediss with the generated CA verified, EVAL) then TLS off and the `lua` build, the master as NodePort (read through a node) and LoadBalancer then ClusterIP again, a volume resize refused on a class without expansion and set back, the claims patched and StorageResizing on a class with it, engine settings read back with CONFIG GET and removed, the metrics exporter published in `status.monitoring.sources` and answering `redis_up 1`, delete with the volumes kept and the data picked up by a new Instance of the same name, delete with `volumesOnDelete: Delete` removing the volumes |
| `sharded` | sharded Instance (cluster mode): create and readiness, the cluster-mode connection Secret, SET/GET of 20 keys through a cluster client, an on-demand Backup of both shards (manifest + one archive per shard) and its deletion emptying the run folder, shard count 2 -> 3 with every key kept, delete with `volumesOnDelete: Delete` removing the volumes of all shards |
| `admission` | the webhook's and schemas' refusals: over 24 pods, an unknown topology parameter, a bad `volumesOnDelete`, a name over 40 characters, no volume size, a sharded Instance restored from a Backup, a time-window backup retention, TLS on a build without it or on a sharded Instance, an unknown variant, a sharded LoadBalancer, source ranges on a NodePort, reserved engine settings (a password, TLS, a value with a line break); on an existing Instance, a topology change, a smaller volume and a bad `volumesOnDelete` |

## Layout

```
test/
  vars.sh                 # versions the suites run against (sourced by make)
  kind.yaml               # kind cluster for make e2e-cluster-up
  integration/
    .chainsaw.yaml        # shared configuration: timeouts, one suite at a time
    lib.sh                # shell helpers the script steps source
    client.yaml           # redis-cli client pod
    backup-storage.yaml   # BackupStorage on the in-cluster SeaweedFS, and an S3 listing pod
    provider-ready.yaml   # assert: provider deployed in everest-system
    core/  sharded/  admission/
      chainsaw-test.yaml  # the steps
      NN-*.yaml           # manifests and asserts, numbered by step
```

Each suite runs in its own namespace, which chainsaw creates and deletes.
The script steps source `lib.sh` (`wait_ready`, `rcli`, `volumes`,
`refused`, ...) and print one `ok:` line per check, so a run's log is its own
evidence.

## Running

Prerequisites: kind, kubectl, helm, docker and chainsaw v0.2.15
(`go install github.com/kyverno/chainsaw@v0.2.15`). From the repository root:

```sh
make e2e-cluster-up                       # kind + OpenEverest 2.0.0-alpha.1 + SeaweedFS S3
make docker-build e2e-load-image          # provider image into kind
make deploy-provider-e2e                  # chart in everest-system, operator included
make test-integration                     # all suites, or test-integration-<suite>
make e2e-cluster-down
```

`make deploy-provider-e2e OPERATOR_ENABLED=false` installs the chart without
the operator, for a cluster that already runs kividb-operator 0.7.1. The
suites expect the chart as release `provider-kividb` in `everest-system`.

## In CI

`.github/workflows/ci.yaml` runs each suite as its own job through the
reusable `.github/workflows/integration-test.yaml`, which does the steps
above on the runner. It publishes nothing.
