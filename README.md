# openeverest-provider-kividb

An [OpenEverest](https://github.com/openeverest/openeverest) provider for
[KiviDB](https://github.com/kividbio/kividb), a Redis-compatible database. It
is a thin layer over [kividb-operator](https://github.com/kividbio/kividb-operator):
the provider turns an OpenEverest `Instance` into the operator's `KividbCluster`
and reports the operator's status back. Its Helm chart installs kividb-operator
too, unless told to use one already in the cluster.

**Status: first slice, built and tested end to end on a kind cluster** with
OpenEverest 2.0.0-alpha.1, kividb-operator 0.7.1 and the KiviDB 1.2.2 / 1.2.1
engine images (2026-12-15). Alpha software on both sides: expect changes.
Nothing has been published yet: no image, chart or release.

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
| `0.1.x` | 2.0.0-alpha.1 | v0.4.0 | 0.7.1 (bundled by default) | 1.2.2 (default), 1.2.1 |

Built with Go 1.27.1 (`go.mod`) against `github.com/openeverest/openeverest/v2`
v2.0.0-alpha.1 and `github.com/kividbio/kividb-operator` v0.7.1. The chart
follows the SDK v0.4.0 template: OpenEverest 2.0.0-alpha.1 has no
contract-version stamping, so the compatibility-check templates of the SDK's
main branch are not part of it.

## Install

OpenEverest 2.0.0-alpha.1 must be installed first. Once the chart is
published:

```sh
helm install provider-kividb oci://ghcr.io/kividbio/openeverest-provider-kividb-chart \
  --version 0.1.0 --namespace everest-system
```

This installs the provider, its `Provider` resource `kividb`, its admission
webhook and kividb-operator 0.7.1 (with its CRDs) in `everest-system`.

### kividb-operator

The chart has an optional dependency on `kividb-operator-chart` 0.7.1
(`oci://ghcr.io/kividbio`), switched by `operator.enabled`, **on by default**.
Values under `operator.` other than `enabled` go to the operator's chart; its
web GUI is off here (`operator.gui.enabled: false`).

- **The cluster already runs kividb-operator:** install with
  `--set operator.enabled=false`. The provider then uses that operator; it
  needs 0.7.1 (the `kividb.io/v1alpha1` API). With the switch off the install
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

## What works

| Capability | State |
|---|---|
| Replicated cluster (topology `replication`): one master and N replicas | tested |
| Sharded cluster (topology `sharded`, KiviDB cluster mode): `spec.topology.parameters.shards` shards of a master and N replicas | tested (2 shards x 2 pods, then 3) |
| Scale replicas | tested: `engine.replicas` maps to the operator's `spec.replicas` |
| Change the shard count | tested: 2 -> 3 shards, the operator moves the slots, every key stays readable |
| Change the version | tested: `spec.version` 1.2.1 -> 1.2.2 rolls the pods, data kept |
| Delete | tested, with the volumes kept (and picked up by a new Instance of the same name) and with them removed: see "Volumes on delete" |
| Version list | `definition/versions.yaml`: 1.2.2 (default), 1.2.1 (deprecated) |
| Resources and volume size | tested |
| Credentials | a 32-character password is generated into `<name>-password` and given to the operator through a `KividbAclConfig` named `<name>`; clients without it get `NOAUTH` |
| Connection details | in the Secret the Instance names in `status.connectionSecretRef` (`<name>-conn`): host, port 6380, user `default`, password, `redis://` URI, `replicasHost` for reads. Replicated: host `<name>-master.<ns>.svc`. Sharded: host `<name>.<ns>.svc` (a seed for a Redis Cluster client), plus `clusterMode: "true"` and `shards` |
| Status | maps the operator's phase, `Ready` condition, pod roles, `cluster_state` and slot moves to availability and convergence; pods are counted into `status.components` |
| Admission | the chart's webhook refuses: a missing volume size, a name over 40 characters, a volume that shrinks, a sharded cluster over 24 pods, a change between `replication` and `sharded`; the published schemas refuse unknown parameters and values |
| kividb-operator | installed by the chart by default, or an existing one used (`operator.enabled=false`) |

## Not yet implemented

- Backups, restores, PITR: kividb-operator has `KividbSnapshotConfig` and an
  agent that writes tar.gz archives to S3, but no restore-into-new-cluster flow
  that maps onto OpenEverest's `BackupClass` / `Restore` model. Needs a design.
- Monitoring: the operator offers `monitoring.enabled` (redis_exporter) and a
  `ServiceMonitor`; the provider declares no monitoring support
  (`definition/monitoring.yaml` is untouched).
- TLS (the `-tls` image variant) and Lua (`-lua`, `-full` variants): only the
  standard variant is offered.
- External exposure (LoadBalancer / NodePort): the operator only creates
  ClusterIP Services.
- Volume resize: a larger size is accepted but the operator applies it only
  by hand; a smaller one is refused.
- Scheduling policy, custom engine config (`KividbConfig`), presets
  (`values.yaml` `presets` is empty).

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
