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

The chart has an optional dependency on `kividb-operator-chart` 0.7.1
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

## Still open

- **Features not built:** backups and restore (needs a design that maps
  kividb-operator's snapshots onto `BackupClass` / `Backup` / `Restore`),
  monitoring (`definition/monitoring.yaml`, the operator's exporter and
  ServiceMonitor), the TLS and Lua/full image variants, external exposure
  (the operator creates ClusterIP Services only), volume resize (the
  operator applies a larger size only by hand).
- **Hub submission:** third-party providers install from the OpenEverest Hub
  through an extension formula pointing at the OCI chart. Not submitted; the
  Hub and upstream repositories require DCO sign-off, and these commits are
  not signed off.
- **SDK update:** the provider is built against OpenEverest
  2.0.0-alpha.1 and provider-sdk v0.4.0. When OpenEverest moves past alpha.1
  the dependency, the generated files and the chart templates (the SDK's
  main branch adds contract-version stamping and compatibility checks) need
  updating, and the suites re-running.
- **Operator version range:** each provider release is tested with one
  kividb-operator version (0.7.1 now); which range an existing operator may
  have with `operator.enabled=false` is not decided.
- **First publication:** the workflows are ready but nothing has been
  tagged; the first `v0.1.0` tag publishes the image, the chart and a GitHub
  release.
