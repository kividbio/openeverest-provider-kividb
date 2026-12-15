# openeverest-provider-kividb

An [OpenEverest](https://github.com/openeverest/openeverest) provider for
[KiviDB](https://github.com/kividbio/kividb), a Redis-compatible database. It
is a thin layer over [kividb-operator](https://github.com/kividbio/kividb-operator):
the provider turns an OpenEverest `Instance` into the operator's `KividbCluster`
and reports the operator's status back. It is not standalone: OpenEverest and
kividb-operator must be installed in the cluster.

**Status: first slice, built and tested end to end on a kind cluster** with
OpenEverest 2.0.0-alpha.1, kividb-operator 0.7.1 and the KiviDB 1.2.2 / 1.2.1
engine images (2026-12-15). Alpha software on both sides: expect changes.

## Versions it is built against

| Piece | Version |
|---|---|
| Go | 1.27.1 (from `go.mod`) |
| OpenEverest (`github.com/openeverest/openeverest/v2`, runtime and APIs) | v2.0.0-alpha.1 |
| Provider SDK (`github.com/openeverest/provider-sdk`, `go tool provider-sdk`) | v0.4.0, whose template is built for 2.0.0-alpha.1 |
| kividb-operator (API types and the operator it drives) | v0.7.1 |
| KiviDB engine images | `docker.io/kividb/kividb:v1.2.2` (default), `:v1.2.1` |

The chart follows the v0.4.0 template: OpenEverest 2.0.0-alpha.1 has no
contract-version stamping, so the compatibility-check templates of the SDK's
main branch are not part of it.

## What works

| Capability | State |
|---|---|
| Replicated cluster (topology `replication`): one master and N replicas | tested |
| Sharded cluster (topology `sharded`, KiviDB cluster mode): `spec.topology.parameters.shards` shards of a master and N replicas | tested (2 shards x 2 pods) |
| Delete | tested: the KividbCluster, its pods, Services and Secrets go; the volumes stay (see "Not yet") |
| Scale replicas | tested: `engine.replicas` maps to the operator's `spec.replicas` |
| Change the shard count | tested: 2 -> 3 shards, the operator moves the slots, every key stays readable |
| Change the version | tested: `spec.version` 1.2.1 -> 1.2.2 rolls the pods, data kept |
| Version list | `definition/versions.yaml`: 1.2.2 (default), 1.2.1 (deprecated) |
| Resources and volume size | tested |
| Credentials | a 32-character password is generated into `<name>-password` and given to the operator through a `KividbAclConfig` named `<name>`; clients without it get `NOAUTH` |
| Connection details | in the Secret the Instance names in `status.connectionSecretRef` (`<name>-conn`): host, port 6380, user `default`, password, `redis://` URI, `replicasHost` for reads. Replicated: host `<name>-master.<ns>.svc`. Sharded: host `<name>.<ns>.svc` (a seed for a Redis Cluster client), plus `clusterMode: "true"` and `shards` |
| Status | maps the operator's phase, `Ready` condition, pod roles, `cluster_state` and slot moves to availability and convergence; pods are counted into `status.components` |
| Admission | the chart's webhook refuses: a missing volume size, a name over 40 characters, a volume that shrinks, a sharded cluster over 24 pods, a change between `replication` and `sharded` |
| Unit tests | `go test ./...` |

## Not yet implemented

- Volumes are kept when an Instance is deleted (the operator's StatefulSets
  keep their PVCs), and an Instance created later with the same name in the
  same namespace gets them back, data included. Whether `Cleanup` should
  delete them is a decision for the maintainer (see DECISIONS.md).
- Backups, restores, PITR: kividb-operator has `KividbSnapshotConfig` and an
  agent that writes tar.gz archives to S3, but no restore-into-new-cluster flow
  that maps onto OpenEverest's `BackupClass` / `Restore` model. Needs a design.
- Monitoring: the operator offers `monitoring.enabled` (redis_exporter) and a
  `ServiceMonitor`; the provider declares no monitoring support
  (`definition/monitoring.yaml` is untouched).
- TLS (`-tls` image variant), Lua (`-lua`, `-full`), scheduling policy,
  expose/LoadBalancer (the operator only creates ClusterIP Services), custom
  engine config (`KividbConfig`), volume resize (manual in the operator).
- The chainsaw suite under `test/integration` is still the template skeleton
  (only the provider-deployed step is enabled) and has not been run.
- Presets (`values.yaml` `presets`) are empty.

## Trying it on kind

```sh
kind create cluster
helm repo add openeverest https://openeverest.github.io/helm-charts/
helm install everest-core openeverest/openeverest --version 2.0.0-alpha.1 \
  --namespace everest-system --create-namespace
helm install kividb-operator oci://ghcr.io/kividbio/kividb-operator-chart --version 0.7.1 \
  --namespace kividb-system --create-namespace
make generate
docker build -t provider-kividb:dev . && kind load docker-image provider-kividb:dev
helm install provider-kividb charts/provider-kividb --namespace everest-system \
  --set image.repository=provider-kividb --set image.tag=dev --set image.pullPolicy=Never
kubectl apply -f examples/instance-example.yaml
kubectl get instances
```

## Layout

Scaffolded from the provider-sdk template (`internal/scaffold/_template`) and
aligned with `provider-sdk init` v0.4.0: `definition/` declares what is
offered, `internal/provider/` implements `Validate` / `Sync` / `Status` /
`Cleanup`, `charts/` is the Helm chart. See the SDK's `PROVIDER_DEVELOPMENT.md`.

## Open decisions for the maintainer

See [DECISIONS.md](DECISIONS.md): where it is published, image registry, what
happens to the volumes on delete.

## Licence

Apache License 2.0, see [LICENSE](LICENSE).
