# openeverest-provider-kividb

An [OpenEverest](https://github.com/openeverest/openeverest) provider for
[KiviDB](https://github.com/kividbio/kividb), a Redis-compatible database. It
is a thin layer over [kividb-operator](https://github.com/kividbio/kividb-operator):
the provider turns an OpenEverest `Instance` into the operator's `KividbCluster`
and reports the operator's status back. Its Helm chart installs kividb-operator
too, unless told to use one already in the cluster.

**Status: alpha, built and tested end to end on a kind cluster** with
OpenEverest 2.0.0-alpha.1, kividb-operator 0.7.2 and the KiviDB 1.3.0 / 1.2.2
engine images (2026-12-16): replicated and sharded clusters, backups and
restore, engine variants and TLS, exposure, volume growth, engine settings
and metrics. Alpha software on both sides: expect changes. No image, chart
or release is published yet; until the first release, install from a clone
of this repository ([From a checkout](#from-a-checkout)).

## Where it is published

| Artifact | Location |
|---|---|
| Container image | `ghcr.io/kividbio/openeverest-provider-kividb:<version>` |
| Helm chart (OCI) | `oci://ghcr.io/kividbio/openeverest-provider-kividb-chart` |

The chart is named `openeverest-provider-kividb-chart`, not
`openeverest-provider-kividb`, because `helm push` appends the chart name to
the OCI path and that path is the image's; kividb-operator does the same
(`oci://ghcr.io/kividbio/kividb-operator-chart`). The deployed objects are
still named `provider-kividb`. Both are published by the workflows in
`.github/workflows` on a version tag (`vX.Y.Z`) only.

## Compatibility

| Provider | OpenEverest | Provider SDK | kividb-operator | KiviDB engine |
|---|---|---|---|---|
| `0.1.x` | 2.0.0-alpha.1 | v0.4.0 | 0.7.2 (bundled by default) | 1.3.0 (default), 1.2.2, 1.2.1 |

Built with Go 1.27.1 (`go.mod`) against `github.com/openeverest/openeverest/v2`
v2.0.0-alpha.1 and `github.com/kividbio/kividb-operator` v0.7.2. The chart
follows the SDK v0.4.0 template: OpenEverest 2.0.0-alpha.1 has no
contract-version stamping, so the compatibility-check templates of the SDK's
main branch are not part of it.

## Install

OpenEverest 2.0.0-alpha.1 must be installed first. From the first release
(`v0.1.0`) on, the chart installs from the registry; before it, use the chart
in a clone as [From a checkout](#from-a-checkout) shows:

```sh
helm install provider-kividb oci://ghcr.io/kividbio/openeverest-provider-kividb-chart \
  --version 0.1.0 --namespace everest-system
```

This installs the provider, its `Provider` resource `kividb`, its admission
webhook and kividb-operator 0.7.2 (with its CRDs) in `everest-system`.

### kividb-operator

The chart has an optional dependency on `kividb-operator-chart` 0.7.2
(`oci://ghcr.io/kividbio`), switched by `operator.enabled`, **on by default**.
Values under `operator.` other than `enabled` go to the operator's chart; its
web GUI is off here (`operator.gui.enabled: false`).

- **The cluster already runs kividb-operator:** install with
  `--set operator.enabled=false`. The provider then uses that operator; it
  needs 0.7.2 (the `kividb.io/v1alpha1` API). With the switch off the install
  fails if the `kividbclusters.kividb.io` CRD is missing.
- **Left on while another kividb-operator runs,** the install fails before it
  creates anything, instead of starting a second operator that would fight
  the first over the same KividbClusters. The message names the operator it
  found and the switch:

  ```
  Error: INSTALLATION FAILED: execution error at (openeverest-provider-kividb-chart/templates/operator-check.yaml:29:4):
  kividb-operator is already installed (ClusterRole kividb-operator-manager-role belongs to Helm release
  "kividb-operator" in namespace "kividb-system"), and operator.enabled=true would install a second one.
  Install with --set operator.enabled=false to use the kividb-operator already in the cluster
  (see the README, "kividb-operator").
  ```

  It detects the operator by its fixed ClusterRole `kividb-operator-manager-role`
  (from the operator's chart or its kustomize manifests) and by Deployments
  labelled `app.kubernetes.io/name=kividb-operator`. The check reads the
  cluster, so `helm template` and a client-side `--dry-run` skip it.
- **CRDs.** Helm installs the operator's CRDs from the dependency's `crds/`
  directory on the first install, skips CRDs that already exist, and never
  upgrades or deletes them (`helm upgrade` and `helm uninstall` leave them
  alone).
- **Operator upgrades.** A provider release that bundles a newer operator
  needs that operator's CRDs applied before the `helm upgrade`, since Helm
  will not do it:

  ```sh
  helm pull oci://ghcr.io/kividbio/kividb-operator-chart --version <new> --untar --untardir /tmp/op
  kubectl apply --server-side --force-conflicts -f /tmp/op/kividb-operator-chart/crds/
  helm upgrade provider-kividb oci://ghcr.io/kividbio/openeverest-provider-kividb-chart \
    --version <provider version> --namespace everest-system --reuse-values
  ```

  With `operator.enabled=false`, upgrade the operator the way it was
  installed; check the compatibility table first.
- **Upgrading to kividb-operator 0.7.2.** The operator's changelog: "Upgrading
  rolls every pod of every cluster once, in the normal ordered rollout: a
  cluster that sets no `spec.image` or `spec.agentImage` also moves to engine
  1.3.0 and agent 0.7.2 in that rollout, and a master with no replica restarts
  in place." The provider always sets `spec.image` from the Instance's
  version: an Instance that names a version keeps it, and one that names none
  follows the provider's default, now 1.3.0 (read the engine's
  [1.3.0 notes](https://github.com/kividbio/kividb/blob/v1.3.0/docs/releases/v1.3.0.md)
  first). Either way the pods roll once
  for the agents' own token. Apply the new CRDs first (above). Every Instance
  of this provider has at least one replica, so each master hands over to it
  before it restarts. The
  operator's `AgentTokenCurrent` condition turns `True` once every cluster's
  agents take their own token; its changelog says to remove the old
  `agent-token` key from the operator's Secret then.
- **Uninstall.** `helm uninstall provider-kividb` removes the provider and,
  with the switch on, the operator. Delete the Instances first: without the
  operator nothing tears their KividbClusters down. The CRDs stay.

### From a checkout

```sh
kind create cluster
helm repo add openeverest https://openeverest.github.io/helm-charts/
helm install everest-core openeverest/openeverest --version 2.0.0-alpha.1 \
  --namespace everest-system --create-namespace
make generate
docker build -t provider-kividb:dev . && kind load docker-image provider-kividb:dev
helm dependency build charts/provider-kividb
helm install provider-kividb charts/provider-kividb --namespace everest-system \
  --set image.repository=provider-kividb --set image.tag=dev --set image.pullPolicy=Never
kubectl apply -f examples/instance-example.yaml
kubectl get instances
```

## Volumes on delete

Deleting an Instance deletes its KividbCluster, pods, Services and Secrets.
What happens to its volumes (the PersistentVolumeClaims of the KiviDB pods) is
the Instance parameter `spec.parameters.volumesOnDelete`, also offered in the
OpenEverest UI:

| Value | On delete |
|---|---|
| `Retain` (the default, also when unset) | The volumes are kept. **A new Instance created later with the same name in the same namespace picks up the old volumes and their data** (and gets a new password). Delete the PersistentVolumeClaims by hand (`kubectl delete pvc -l kividb.io/cluster=<name>`) to start empty. |
| `Delete` | Once the KividbCluster and its pods are gone, the provider deletes the instance's PersistentVolumeClaims (every shard's, also of shards scaled away) and the delete finishes when they are gone. The data is lost. |

It can be changed on an existing Instance at any time before the delete:

```yaml
spec:
  parameters:
    volumesOnDelete: Delete
```

Whether the underlying PersistentVolumes go too is the StorageClass's
`reclaimPolicy`.

## Backups and restore

Backups use OpenEverest's backup API (`backup.openeverest.io`) on top of
kividb-operator's snapshots: each backup is a tar.gz archive of a master's
data directory in an S3-compatible bucket. The chart ships the BackupClass
`kividb-snapshot`; storage is a `BackupStorage` of the class `s3`
(`examples/backup-storage.yaml`).

Turn backups on in the Instance and name the storage
(`examples/instance-with-backups.yaml`):

```yaml
spec:
  backup:
    enabled: true
    classRef:
      name: kividb-snapshot
    storages:
      - storageRef:
          name: s3
        schedules:            # optional
          - name: nightly
            enabled: true
            cron: "0 3 * * *"
            retention:
              type: count
              count: 7
```

The provider writes the destination into a `KividbSnapshotConfig`
(`<name>-snapshots`, under the path OpenEverest gives the Instance in the
bucket) and the operator keeps a backup CronJob, `<name>-backup`.

| Action | How | What happens |
|---|---|---|
| On-demand backup | a `Backup` naming the Instance, `kividb-snapshot` and the storage | a Job made from the operator's CronJob, named after the Backup, archives the master (each shard's master, with a `manifest.json`, for a sharded Instance); the operator records it as a `KividbSnapshot` of the same name, and the Backup reports `Succeeded` with the size and the object key. The Backup's name is at most 63 characters (it names the Job) |
| Scheduled backups | one enabled schedule in `spec.backup.storages[0].schedules` | the CronJob runs on that cron; each run appears as a `Backup` named after the run, with `spec.scheduleName` set |
| Restore | a new Instance with `spec.dataSource` naming the Backup and the same storage in `spec.backup` (`examples/instance-from-backup.yaml`) | the provider creates the KividbCluster with `bootstrapFromSnapshot`; the operator seeds the volumes from the archive before the pods start. OpenEverest tracks it as the Restore `<name>-datasource`; the Instance reports `Restoring` until it is done |
| Delete a backup | delete the `Backup` | with `deletionPolicy: Delete` (the default) the provider deletes the archive (a sharded run's whole folder) from the bucket; with `Retain` it stays |

Limits, all from kividb-operator 0.7.2, refused with a message saying so:

- **Restore only into a new, replicated Instance.** A `Restore` into a
  running Instance fails ("kividb-operator 0.7.2 cannot restore into a
  running instance; create a new Instance with spec.dataSource naming the
  Backup"). A sharded Instance with `spec.dataSource` is refused at
  admission. Sharded backups are taken and kept but cannot be restored by
  this operator version.
- No point-in-time recovery; one storage and one enabled schedule per
  Instance; retention by `count` only (`type: time` is refused).
- **Retention counts every archive of the Instance in the bucket, on-demand
  ones included.** With `count: 7`, the eighth archive, scheduled or not,
  makes the operator delete the oldest, even if a `Backup` still names it.
  Without a schedule nothing is pruned.
- Changing the retention count (adding or removing a schedule with one
  included) restarts the pods one at a time, with a switchover for the
  master: kividb-operator 0.7.2 hands the count to each pod's agent.
- Backups wait for the cluster to run with a ready master.
- S3 over TLS: `spec.tls.insecureSkipVerify` is honoured; a custom CA is not
  (the operator's backup agent has no CA setting).
- Without a schedule the CronJob carries a schedule that never fires
  (`0 0 31 2 *`); Kubernetes logs an `InvalidSchedule` warning event for it,
  which is harmless.

## Engine variants and TLS

KiviDB ships four builds of each version. The engine parameter `variant`
picks one; the image is the version's image with the build's tag suffix
(`docker.io/kividb/kividb:v1.3.0-lua`):

| `spec.components.engine.parameters.variant` | Build |
|---|---|
| `standard` (default) | no TLS listener, no Lua scripting |
| `lua` | Lua scripting: `EVAL`, `EVALSHA`, `FUNCTION` |
| `tls` | the TLS listener |
| `full` | TLS and Lua |

Changing the variant rolls the pods, one at a time, with the data kept. An
image override (`spec.components.engine.image`) is run as it is; `variant`
then only tells the operator which build it is.

TLS for clients is an Instance parameter (`examples/instance-tls.yaml`):

```yaml
spec:
  parameters:
    tls:
      enabled: true
      # certificateSecretName: my-cert   # tls.crt, tls.key, ca.crt
  components:
    engine:
      parameters:
        variant: full    # or tls
```

- Without `certificateSecretName` the provider generates a CA and a server
  certificate (ECDSA P-256, valid 10 years, not renewed) into `<name>-tls`,
  for the names of the Instance's Services and pods
  (`<name>-master.<ns>.svc` and the rest). With it, the named Secret is used
  as it is; renew it there (cert-manager does) and the pods pick it up when
  they restart.
- The connection Secret then carries what a client needs: `port` 6443,
  `uri` `rediss://default:<password>@<name>-master.<ns>.svc:6443`,
  `scheme: rediss`, `tls: "true"` and the CA as `ca.crt` (when the
  certificate Secret has one). Without TLS, `scheme` is `redis`.
- The plaintext port 6380 stays open (`plaintextPort` in the connection
  Secret): kividb-operator 0.7.2 always configures it, and replication
  between the pods uses it. TLS is between clients and the server; clients
  are not asked for certificates.
- Refused with a message: TLS on the `standard` or `lua` build ("has no
  TLS listener"), and TLS on a sharded Instance (kividb-operator 0.7.2
  announces only the plaintext port to cluster clients). A variant name
  other than the four is refused by the schema.
- Turning TLS off later points the connection Secret back at 6380 and
  removes the engine config; the generated `<name>-tls` Secret is kept (it
  goes with the Instance).
- A client outside the cluster (feature "Exposure" below) connecting by IP
  or an external name does not match the generated certificate's names:
  bring a certificate for that name.

## Exposure

A replicated Instance's master can be reached from outside the Kubernetes
cluster through OpenEverest's component Service settings
(`examples/instance-exposed.yaml`):

```yaml
spec:
  components:
    engine:
      service:
        serviceType: LoadBalancer        # ClusterIP (default), NodePort, LoadBalancer
        annotations:                     # copied to the Service, e.g. an internal load balancer
          service.beta.kubernetes.io/azure-load-balancer-internal: "true"
        loadBalancerService:
          sourceRanges: ["203.0.113.0/24"]
```

- The settings go to the master Service (`<name>-master`), which kividb-operator
  0.7.2 creates and owns; the replicas Service stays `ClusterIP`. The type
  can be changed on a running Instance, and removing `service` sets it back
  to `ClusterIP`.
- The connection Secret gains `exposure` (`NodePort` or `LoadBalancer`) and
  `externalPort` (the node port, or the load balancer's port), and for a
  load balancer `externalHost` once the cloud has assigned an address (the
  provider watches the Service, so the Secret is updated when that happens).
  With TLS on, `externalPort` is the TLS port's. `host` and `uri` stay the
  in-cluster address.
- With TLS, an external name or IP is not in the generated certificate:
  bring a certificate for it (`tls.certificateSecretName`).
- Refused with a message: `sourceRanges` on a type other than
  `LoadBalancer`, and any type other than `ClusterIP` on a sharded Instance.
  Cluster clients connect to each node at the address that node announces,
  which a single load balancer or node port does not give, and the operator
  makes no per-node load balancers. To reach a sharded Instance from
  outside, create one `LoadBalancer` Service per pod yourself and label it
  `kividb.io/announce=true` (the operator then announces its address, on the
  plaintext client port only); see the kividb-operator documentation on
  external access.

## Volume resize

Raise `spec.components.engine.storage.size` to grow the volumes of a
running Instance (`examples/instance-resize.yaml`). kividb-operator 0.7.2
cannot do this itself (a StatefulSet's claim templates cannot change), so
the provider asks each of the Instance's PersistentVolumeClaims for the new
size, and the StorageClass's CSI driver grows the volume, online where the
driver supports it.

- While a claim is smaller than asked, the Instance reports the
  `StorageResizing` condition ("Growing N volume(s) to 2Gi") and is not
  converged; it ends when every claim has the size.
- Only where the class allows it: when the claims' StorageClass does not
  set `allowVolumeExpansion: true`, the larger size is shown as a warning
  at admission and the Instance is held (`ReferencesResolved` False) with
  "StorageClass standard does not allow volume expansion
  (allowVolumeExpansion is not true), so the volumes stay at 1Gi: set the
  size back to 1Gi, or move the data to a new Instance on a class that
  allows expansion". Nothing is changed while it is held; setting the size
  back releases it. (kind's `standard` class is such a class.)
- A smaller size is refused at admission ("the volume size cannot
  shrink"): volumes cannot shrink.
- Claims created later by a scale-up start at the size the cluster was
  created with and are grown the same way.
- Sharded Instances: every shard's claims are grown.

## Engine configuration

Engine settings (kividb.conf directives) go in the engine parameter
`configuration` (`examples/instance-config.yaml`):

```yaml
spec:
  components:
    engine:
      parameters:
        configuration:
          maxmemory: 100mb
          maxmemory-policy: allkeys-lru
          notify-keyspace-events: Ex
```

- The provider writes them into the Instance's `KividbConfig` (named after
  the Instance, shared with TLS); kividb-operator 0.7.2 renders them into
  kividb.conf and restarts the pods one at a time, with a switchover for
  the master. Removing `configuration` restores the defaults the same way.
- Refused at admission, with the reason: settings the operator or the
  provider own (`port`, `bind`, `protected-mode`, `replicaof`, `dir`,
  `dbfilename`, the AOF file names, `logfile`, `daemonize`, ...), passwords
  and users (`requirepass`, `masterauth`, `aclfile`, `user`), TLS (`tls-*`:
  use `spec.parameters.tls`), cluster mode (`cluster-*`), and settings that
  load code or hide commands (`loadmodule`, `include`, `rename-command`,
  `enable-debug-command`, `enable-module-command`,
  `enable-protected-configs`). Names must be lower-case directive names;
  values one line, at most 1024 characters; at most 64 settings.
- Values are not checked against the engine: a misspelt name or a value
  the engine rejects stops the first restarted pod from starting (its log
  says `unknown directive 'maxmemroy'`), while the pods not yet restarted,
  the master included, keep serving. The Instance's status does not name
  the cause; correct or remove the setting to continue.

## Monitoring

The provider takes part in OpenEverest monitoring as a source of metrics
(`definition/monitoring.yaml`: component type `kividb`, `metrics:
Exporter`). KiviDB has no OpenMetrics endpoint of its own; kividb-operator
0.7.2 can run a redis_exporter sidecar in every pod (port `metrics`, 9121),
and the provider turns it on while it is needed:

- while a monitoring class bound to the Instance (through
  `spec.monitoring.destinations`) requires metrics, or
- while `spec.monitoring.sources.metrics.policy` is `Always`
  (`examples/instance-monitoring.yaml`), for scraping it yourself.

When the exporter is serving, its endpoint is published in the Instance's
`status.monitoring.sources.metrics` (component `engine`, kind `kividb`, port
`metrics`, path `/metrics`, the Instance's pod labels), which monitoring
extensions turn into scrape configuration. Turning the exporter on or off
restarts the pods one at a time.

Not offered: `connection` sources (monitoring agents connecting over the
Redis protocol with a monitor credential), class-requested pod
annotations, and ProviderManaged integrations such as PMM. Monitoring
classes that select on a component kind see `kividb`.

## What works

| Capability | State |
|---|---|
| Replicated cluster (topology `replication`): one master and N replicas | tested |
| Sharded cluster (topology `sharded`, KiviDB cluster mode): `spec.topology.parameters.shards` shards of a master and N replicas | tested (2 shards x 2 pods, then 3) |
| Scale replicas | tested: `engine.replicas` maps to the operator's `spec.replicas`; at least 1 (kividb-operator 0.7.2 runs its default of 2 when given 0, so 0 is refused) |
| Change the shard count | tested: 2 -> 3 shards, the operator moves the slots, every key stays readable |
| Change the version | tested: `spec.version` 1.2.2 -> 1.3.0 rolls the pods, data kept |
| Delete | tested, with the volumes kept (and picked up by a new Instance of the same name) and with them removed: see "Volumes on delete" |
| Version list | `definition/versions.yaml`: 1.3.0 (default), 1.2.2, 1.2.1 (deprecated) |
| Resources and volume size | tested; growing the volumes too, where the StorageClass allows expansion: see "Volume resize" |
| Credentials | a 32-character password is generated into `<name>-password` and given to the operator through a `KividbAclConfig` named `<name>`; clients without it get `NOAUTH` |
| Connection details | in the Secret the Instance names in `status.connectionSecretRef` (`<name>-conn`): host, port 6380, user `default`, password, `redis://` URI, `replicasHost` for reads. Replicated: host `<name>-master.<ns>.svc`. Sharded: host `<name>.<ns>.svc` (a seed for a Redis Cluster client), plus `clusterMode: "true"` and `shards` |
| Status | maps the operator's phase, `Ready` condition, pod roles, `cluster_state` and slot moves to availability and convergence; pods are counted into `status.components` |
| Admission | the chart's webhook refuses: a missing volume size, a name over 40 characters, a volume that shrinks, a sharded cluster over 24 pods, a change between `replication` and `sharded`, a sharded Instance restored from a Backup, a time-window backup retention, two enabled backup schedules, TLS on a build without it or on a sharded Instance, a sharded Instance outside ClusterIP, load-balancer source ranges on another Service type, engine settings the operator or provider own; the published schemas refuse unknown parameters and values |
| Backups | tested: on-demand and scheduled backups to S3 (replicated and sharded), a new replicated Instance seeded from a Backup, Backup deletion removing the archive: see "Backups and restore" |
| Engine builds and TLS | tested: the `full` build with TLS on (rediss, the generated CA verified by the client, Lua), then TLS off and the `lua` build with the data kept: see "Engine variants and TLS" |
| Engine configuration | tested: `maxmemory` and `maxmemory-policy` reach the engine through the Instance's KividbConfig, then removed again: see "Engine configuration" |
| Monitoring | tested: with the metrics policy `Always` the operator's redis_exporter runs, its endpoint is published in `status.monitoring.sources` and answers `redis_up 1`; removed again: see "Monitoring" |
| Exposure | tested: a replicated master as NodePort (read through a node's address) and LoadBalancer (annotations and source ranges on the Service), then back to ClusterIP: see "Exposure" |
| kividb-operator | installed by the chart by default, or an existing one used (`operator.enabled=false`) |

## Not yet implemented

- Point-in-time recovery, restore into a running Instance, restore into a
  sharded Instance: kividb-operator 0.7.2 cannot do them (see "Backups and
  restore").
- Monitoring beyond metrics: connection sources, class-requested pod
  annotations, ProviderManaged integrations (see "Monitoring").
- External exposure of a sharded Instance: kividb-operator 0.7.2 makes its
  Services ClusterIP only (see "Exposure" for the manual way).
- Scheduling policy, presets (`values.yaml` `presets` is empty).

## Testing

- Unit tests: `make test-unit` (`go test -race ./...`).
- End-to-end suites (chainsaw, `test/integration`): `core` (replicated
  lifecycle), `sharded`, `admission`, against the real kividb-operator. On a
  kind cluster:
  `make e2e-cluster-up docker-build e2e-load-image deploy-provider-e2e test-integration`.
  See [test/integration/README.md](test/integration/README.md).

## Layout

Scaffolded from the provider-sdk template (`internal/scaffold/_template`) and
aligned with `provider-sdk init` v0.4.0: `definition/` declares what is
offered, `internal/provider/` implements `Validate` / `Sync` / `Status` /
`Cleanup`, `charts/` is the Helm chart. See the SDK's `PROVIDER_DEVELOPMENT.md`.

## Decisions

[DECISIONS.md](DECISIONS.md) records what was decided and what is still open.

## Licence

Apache License 2.0, see [LICENSE](LICENSE).
