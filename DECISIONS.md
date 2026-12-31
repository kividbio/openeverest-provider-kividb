# Decisions

## Decided

### Licence: Apache-2.0 (2026-12-15)

The repository is under the Apache License 2.0 (see `LICENSE`), the same as
OpenEverest, its other providers and kividb-operator. The image label
`org.opencontainers.image.licenses=Apache-2.0` in `.github/workflows/build.yaml`
matches. KiviDB itself is AGPLv3; this provider does not link to it.

### Module path, repository name, visibility (2026-12-15)

The repository is `github.com/kividbio/openeverest-provider-kividb`, private for
now. Go module `github.com/kividbio/openeverest-provider-kividb`, provider name
`kividb`, deployed object names `provider-kividb` (the SDK convention
`provider-<name>`).

### Where it is published (2026-12-15)

Image and chart go to GHCR under the kividbio organisation:

- image `ghcr.io/kividbio/openeverest-provider-kividb`;
- chart `oci://ghcr.io/kividbio/openeverest-provider-kividb-chart`: the chart
  is named `openeverest-provider-kividb-chart` because `helm push` appends the
  chart name to the OCI path, which would otherwise be the image's. This
  follows kividb-operator (`oci://ghcr.io/kividbio/kividb-operator-chart`,
  image elsewhere). The name stays out of object names: `_helpers.tpl` uses
  the literal `provider-kividb`.

Every default that pointed at `ghcr.io/openeverest/...` was replaced (values,
both Makefiles, the Tiltfile, the workflows), and `Chart.yaml` `home`,
`sources` and `maintainers` name this repository and kividbio. The image
workflow (`build.yaml`) runs on version tags only; `release.yaml` follows a
successful tag build; `ci.yaml` (pull requests and pushes to `main`) builds
and tests without publishing. Nothing has been pushed, tagged or released.

### Volumes on delete (2026-12-15)

Kept by default; an Instance-level parameter deletes them. The SDK's
parameter schema allows Instance-wide parameters (`parametersSchema` in
`definition/provider.yaml`, published as `Provider.spec.parametersSchema`
and validated by the runtime against `Instance.spec.parameters`), as the
Percona MongoDB provider does for TLS, so the choice is per instance:

- `spec.parameters.volumesOnDelete: Retain` (the default, also when unset):
  the PersistentVolumeClaims stay; a new Instance with the same name in the
  same namespace picks up the old data. The README says so.
- `spec.parameters.volumesOnDelete: Delete`: `Cleanup` deletes the
  KividbCluster, waits until it and its pods are gone, then deletes the
  claims labelled `kividb.io/cluster=<name>` (every shard) and waits until
  they are gone. The ClusterRole has `get/list/watch/delete` on
  `persistentvolumeclaims`.

The words are those of a StatefulSet's `persistentVolumeClaimRetentionPolicy`.
The value can change at any time before the delete. Unit tests
(`internal/provider/volumes_test.go`) and the e2e suites cover both.

### Bundling the operator (2026-12-15)

The chart has an optional dependency on `kividb-operator-chart` 0.7.2
(`oci://ghcr.io/kividbio`, alias `operator`), switched by `operator.enabled`,
default on, so one `helm install` (or one Hub install) is enough. With it off
the provider uses an operator already in the cluster.

- Left on while another kividb-operator runs, the install fails with a
  message naming it and the switch (`templates/operator-check.yaml`, which
  looks for the fixed ClusterRole `kividb-operator-manager-role` and for
  `app.kubernetes.io/name=kividb-operator` Deployments of other releases).
  Without the check Helm would skip the existing CRDs and start a second
  operator; for a Helm-installed operator the ClusterRole ownership conflict
  would also stop it, with a less clear message.
- Off with no `kividbclusters.kividb.io` CRD, the install fails too.
- CRDs: Helm installs the dependency's `crds/` on the first install only and
  never upgrades them. On an operator upgrade the user applies the new CRDs
  first (README, "kividb-operator").
- The operator's web GUI is off in the bundle (`operator.gui.enabled: false`).

### End-to-end suite and CI (2026-12-15)

The template's skeleton chainsaw suite is replaced by three suites run
against the real operator on kind (`test/integration`: `core`, `sharded`,
`admission`); `ci.yaml` runs each through `integration-test.yaml`, which
installs OpenEverest from its released chart instead of building the
controller from source.

### Backups and restore (2026-12-15)

Built on the SDK's backup model: the chart ships one BackupClass,
`kividb-snapshot` (S3 only, no PITR, one storage, one schedule), and the
provider implements `BackupProvider`, `BackupWatcher` and `BackupMirror`.

- **Destination:** `spec.backup.storages[0]` becomes a
  `KividbSnapshotConfig` `<instance>-snapshots` (bucket, endpoint, region,
  path style, credentials Secret, the path prefix OpenEverest resolves for
  the Instance), referenced by the KividbCluster. Source: the master.
- **On-demand backup:** a Job made from the operator's CronJob
  `<instance>-backup`, as `kubectl create job --from=cronjob/...` does, named
  after the Backup and owned by it. The operator records any such Job as a
  KividbSnapshot; the provider adopts it (controller reference to the
  Backup) so its changes reach the Backup. Building the Job from the
  operator's own template keeps the agent image, token and arguments the
  operator's.
- **No schedule:** the CronJob still exists (it is the Job template) with a
  schedule that never fires, `0 0 31 2 *`, and retention 1000; the
  operator's schema has no suspend field and treats retention 0 as unset.
- **Scheduled runs** are mirrored into Backups named after the run.
- **Restore:** only through `spec.dataSource` on a new replicated Instance,
  mapped to `bootstrapFromSnapshot`; the operator 0.7.2 has no in-place
  restore and refuses a sharded bootstrap, so those are refused with a
  message instead of half-working.
- **Deleting a Backup** with `deletionPolicy: Delete` deletes the archive
  from the bucket with the provider's own S3 client (the operator only
  prunes by count); a sharded run's whole folder goes.

### Engine variants and TLS (2026-12-15)

The SDK has no model for an image build or for TLS; the PSMDB provider
models TLS as Instance parameters, and this provider does the same.

- **Variant** is an engine component parameter (`standard`, `lua`, `tls`,
  `full`); the image is the catalog image with the tag suffix, so
  `versions.yaml` keeps one entry per version.
- **TLS** is the Instance parameter `tls` (`enabled`,
  `certificateSecretName`). TLS needs the `tls` or `full` build and is
  refused otherwise rather than switching the build silently.
- **Certificates:** generated by the provider (a CA per Instance, 10 years,
  no renewal) unless a Secret is named; cert-manager is not required. The
  engine gets no CA, so it does not ask clients for certificates.
- **Connection Secret:** with TLS on, `port`/`uri` point at the TLS
  listener and `ca.crt` is added; `plaintextPort` keeps 6380, which the
  operator always opens.
- **Sharded + TLS is refused:** kividb-operator 0.7.2 owns `tls-cluster`
  and announces the plaintext port, so cluster clients would be redirected
  to plaintext.

### Exposure (2026-12-15)

OpenEverest models exposure on the component: `spec.components.<c>.service`
(`serviceType`, `annotations`, `loadBalancerService.sourceRanges`). The
provider uses that model rather than an Instance parameter.

- **Replicated:** the settings go to the operator's master Service; the
  replicas Service stays ClusterIP (reads from outside are not offered).
- **Connection Secret:** `host`/`uri` stay the in-cluster address; the
  external address is added as `externalHost`/`externalPort`/`exposure`,
  read from the Service (the provider watches it), so in-cluster clients
  keep working unchanged.
- **Sharded is refused** outside ClusterIP: cluster clients follow each
  node's announced address, and kividb-operator 0.7.2 creates only ClusterIP
  Services for a sharded cluster. Its per-pod `kividb.io/announce` Services
  are a manual step documented in the README rather than something the
  provider creates.

### Volume resize (2026-12-15)

The SDK models a resize as the `StorageResizing` operation on the
Instance; it has no hook beyond Sync. kividb-operator 0.7.2 does not
propagate a new size (claim templates are immutable), so the provider
patches the claims itself.

- **Grow only, where the class allows it:** the StorageClass's
  `allowVolumeExpansion` is checked in `ValidateReferences`, so admission
  warns and the runtime holds the Instance (`ReferencesResolved` False)
  with the reason, instead of patching claims Kubernetes would refuse.
- **Going back:** a size refused for the class may be set back to the
  volumes' size (otherwise the shrink rule would leave the Instance stuck).
- **Not rewriting the StatefulSet:** claims created by a later scale-up
  start at the original size and are grown the same way, rather than
  recreating the StatefulSet with a new template.

### Engine configuration (2026-12-15)

OpenEverest has no configuration model of its own in v2.0.0-alpha.1; the
engine component's `parameters` are the place for engine-specific
settings, so `configuration` is a map there, written into the Instance's
KividbConfig.

- **Deny list, not allow list:** KiviDB has many directives and versions
  add more; the provider refuses what the operator or provider own and
  what loads code, and passes the rest. A misspelt name is caught by the
  engine at start-up, not at admission.
- **One KividbConfig per Instance** for settings and TLS.

### Monitoring (2026-12-15)

Built the way the SDK models it (`MonitoringSourcesProvider`,
`RequiredSources`), as the Valkey provider does: `metrics: Exporter` for
the `kividb` component type. The operator's redis_exporter sidecar runs
while a bound class needs metrics or the metrics policy is `Always`, and
its endpoint is published in `status.monitoring.sources`.

- **Not declared:** `connection` (agents connecting over the Redis
  protocol with a monitor credential: the provider has no monitor user),
  `podMetadata` (class-requested pod annotations), and ProviderManaged
  integrations such as PMM (none exists for KiviDB).
- **Component kind** stays `kividb`; classes that filter on `redis` or
  `valkey` dashboards will not match it. See "Still open".

### KiviDB 1.3.3 (2027-01-01)

The engine catalog has 1.3.3 as the default, and keeps 1.3.2, 1.3.1, 1.3.0,
1.2.2 and 1.2.1 (deprecated). 1.3.3 is a patch release of 1.3.0: an Instance
moves to it by changing `spec.version`, and the pods roll replicas first. The
bundled operator stays 0.7.2, for the reason given under 1.3.1.

### KiviDB 1.3.2 (2026-12-30)

The engine catalog has 1.3.2 as the default, and keeps 1.3.1, 1.3.0, 1.2.2 and
1.2.1 (deprecated). 1.3.2 is a patch release of 1.3.0: an Instance moves to it by
changing `spec.version`, and the pods roll replicas first. The bundled operator
stays 0.7.2, for the reason given under 1.3.1.

### KiviDB 1.3.1 (2026-12-27)

The engine catalog has 1.3.1 as the default, and keeps 1.3.0, 1.2.2 and 1.2.1
(deprecated). 1.3.1 is a patch release of 1.3.0, so an Instance moves from
1.3.0 by changing `spec.version`; the pods roll replicas first. The bundled
operator stays 0.7.2: the provider always sets `spec.image` (from the
Instance's version, or from `spec.components.engine.image` when that is set, and
then changing the version does not change the image), so the operator's own
default engine does not matter here.

### kividb-operator 0.7.2 and KiviDB 1.3.0 (2026-12-16)

The chart bundles kividb-operator-chart 0.7.2 and the Go module follows
`github.com/kividbio/kividb-operator` v0.7.2. The engine catalog has 1.3.0
(the default, as it is the operator's), 1.2.2 and 1.2.1 (deprecated, kept so
existing Instances can still name it; no rule here says to drop it).

Each statement above that named an operator version was checked against the
operator's 0.7.2 changelog, CONFIGURATION.md and ROADMAP.md, and is true of
0.7.2 as it was of 0.7.1 (none is changed by a changelog entry):

- no in-place restore, and a sharded `bootstrapFromSnapshot` is refused
  (ROADMAP.md, "In-place restore of an already-running cluster from a
  snapshot", still planned);
- `tls-cluster` is set by the operator (CONFIGURATION.md: "The operator sets
  every cluster-mode directive (`cluster-*`, ..., `tls-cluster`)");
- a sharded cluster's Services are all ClusterIP (CONFIGURATION.md: "Services,
  all ClusterIP; the operator never creates a load balancer");
- a `replicas` of 0 reads as unset and takes the default 2 (the field is
  `omitempty` with `default=2`).

Two entries change what the provider sees, and neither needs code:

- **`AgentTokenCurrent`:** the 0.7.2 changelog adds "The new
  `AgentTokenCurrent` condition is `True` once a cluster's agents all take
  their own token". The provider maps only the `Ready` condition and the
  phase of a KividbCluster (`internal/provider/status.go`), and reads no
  agent token or operator Secret anywhere (its on-demand backup Jobs are made
  from the operator's CronJob, which carries the cluster's own token), so the
  condition is left unmapped. It is informational for the operator's
  administrator.
- **`StorageResizePending`:** the 0.7.2 changelog adds "A larger size sets the
  condition `StorageResizePending` and a Warning Event ... A smaller size is
  refused as an invalid spec". The provider grows the claims itself and
  sets the KividbCluster's `spec.storage.size` to the new size, so after a
  grow the operator reports `StorageResizePending` (its StatefulSet claim
  template stays at the original size) and keeps doing so. It does not touch
  `Ready`, which is what the provider reads, so the Instance is not affected.
  The shrink refusal cannot be reached from an Instance, since admission
  already refuses a size below the volumes'.

Upgrading an existing install from 0.7.1 rolls every pod of every cluster
once (README, "Operator upgrades"); that upgrade path is not exercised by the
test suites, which install the operator fresh.

### What the OpenEverest UI shows (2026-12-16)

- **Resource fields:** the Resources step's CPU, Memory and Disk are
  `quantity` fields. The UI's number input holds an amount in the field's
  `unit` and writes it back as a quantity string, so the topologies declare
  `defaultValue: 10` with `unit: Gi` (Disk) and `defaultValue: 1`,
  `unit: Gi` (Memory) as the first-party providers do. A quantity string as
  the default (`10Gi`) is not a number, so the input comes up blank and the
  summary and overview show raw bytes. Instances with byte counts in
  `spec.components.engine` keep reconciling: the provider reads them as
  Kubernetes quantities.
- **Backup dialogs:** the snapshot class takes no parameters, so it ships no
  `uiSchema`. An empty `backup` section makes the UI print that the class
  schema is not valid.

## Still open

- **Features not built:** monitoring connection sources, pod annotations
  and integrations; external exposure of a sharded Instance
  (the operator creates ClusterIP Services only).
- **Hub submission:** third-party providers install from the OpenEverest Hub
  through an extension formula pointing at the OCI chart. Not submitted; the
  Hub and upstream repositories require DCO sign-off, and these commits are
  not signed off.
- **SDK update:** the provider is built against OpenEverest
  2.0.0-alpha.1 and provider-sdk v0.4.0. When OpenEverest moves past alpha.1
  the dependency, the generated files and the chart templates (the SDK's
  main branch adds contract-version stamping and compatibility checks) need
  updating, and the suites re-running.
- **Backup retention vs on-demand backups:** the operator's retention count
  covers every archive of the cluster folder, so a schedule with `count: N`
  also prunes the archives of on-demand Backups, which then still show
  `Succeeded`. Options: document it (done), give on-demand Backups their own
  folder (needs an operator change: the path prefix is per config), or ask
  for an operator change that prunes scheduled runs only.
- **TLS certificate renewal:** generated certificates last 10 years and
  are not renewed; a renewal (or cert-manager integration) and a TLS-only
  mode (needs the operator to stop opening the plaintext port) are open.
- **Monitoring component kind:** the `kividb` type's kind is `kividb`.
  Monitoring classes match on it; whether KiviDB should present itself as
  `redis` (its exporter's metrics are redis_exporter's) is a choice for
  when classes for Redis-compatible engines exist.
- **Operator version range:** each provider release is tested with one
  kividb-operator version (0.7.2 now); which range an existing operator may
  have with `operator.enabled=false` is not decided.
- **First publication:** the workflows are ready but nothing has been
  tagged; the first `v0.1.0` tag publishes the image, the chart and a GitHub
  release.
