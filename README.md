# openeverest-provider-kividb

An [OpenEverest](https://github.com/openeverest/openeverest) provider for
[KiviDB](https://github.com/kividbio/kividb), a Redis-compatible database. It
is a thin layer over [kividb-operator](https://github.com/kividbio/kividb-operator):
the provider turns an OpenEverest `Instance` into the operator's `KividbCluster`
and reports the operator's status back. It is not standalone: OpenEverest and
kividb-operator must be installed in the cluster.

**Status: first slice, never compiled or run.** The code was written against
the OpenEverest provider SDK and runtime sources as read on 2026-12-14 (SDK
template, `provider-example`, `provider-valkey`), on a machine that cannot run
Go. Treat every line as unbuilt until `make generate && go build ./... && go test ./...`
has passed.

## What works (written, not yet run)

| Capability | State |
|---|---|
| Create a single-shard KiviDB with N replicas | written (`internal/provider/provider.go`, `cluster.go`) |
| Delete | written (`Cleanup`) |
| Scale replicas | written: `engine.replicas` maps to the operator's `spec.replicas` |
| Version list | `definition/versions.yaml`: 1.2.2 (default), 1.2.1 (deprecated) |
| Resources and volume size | written |
| Credentials | a 32-character password is generated into `<name>-password` and given to the operator through a `KividbAclConfig` named `<name>` |
| Connection details | host `<name>-master.<ns>.svc`, port 6380, user `default`, password, `redis://` URI, plus `replicasHost` for reads |
| Status | written: maps the operator's phase, `Ready` condition and pod roles to availability and convergence |
| Unit tests | `internal/provider/kividb_test.go` (pure helpers: spec building, connection details, status mapping, validation rules) |

## Not yet implemented

- Backups, restores, PITR: kividb-operator has `KividbSnapshotConfig` and an
  agent that writes tar.gz archives to S3, but no restore-into-new-cluster flow
  that maps onto OpenEverest's `BackupClass` / `Restore` model. Needs a design.
- Monitoring: the operator offers `monitoring.enabled` (redis_exporter) and a
  `ServiceMonitor`; the provider declares no monitoring support
  (`definition/monitoring.yaml` is untouched).
- Sharded topology (operator `spec.shards`), TLS (`-tls` image variant), Lua
  (`-lua`, `-full`), scheduling policy, expose/LoadBalancer (the operator only
  creates ClusterIP Services), custom engine config (`KividbConfig`),
  upgrades beyond changing the image, volume resize (manual in the operator).
- `charts/provider-kividb/generated/*` is still the scaffold placeholder: run
  `make generate` (needs Go) to build the Provider CR spec from `definition/`.
- `go.sum` is missing: run `go mod tidy`.

## Layout

Scaffolded from the provider-sdk template (`internal/scaffold/_template`),
rendered by hand because `provider-sdk init` could not be run:
`definition/` declares what is offered, `internal/provider/` implements
`Validate` / `Sync` / `Status` / `Cleanup`, `charts/` is the Helm chart.
See the SDK's `PROVIDER_DEVELOPMENT.md`.

## Open decisions for the maintainer

See [DECISIONS.md](DECISIONS.md): licence, repository name and owner, where it
is published.
