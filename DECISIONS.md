# Decisions left to the maintainer

## Licence: Apache-2.0 (decided 2026-12-15)

The repository is under the Apache License 2.0 (see `LICENSE`), the same as
OpenEverest, its other providers and kividb-operator. The image label
`org.opencontainers.image.licenses=Apache-2.0` in `.github/workflows/build.yaml`
matches. KiviDB itself is AGPLv3; this provider does not link to it.

## Module path, repository name, visibility (decided 2026-12-15)

The repository is `github.com/kividbio/openeverest-provider-kividb`, private for now.

Placeholders used: Go module `github.com/kividbio/openeverest-provider-kividb`,
chart/image/project name `provider-kividb`, provider name `kividb`. The SDK
convention is `provider-<name>`. Nothing was pushed or created on GitHub.

## Where it is published

Third-party providers install from the OpenEverest Hub by an extension formula
(a pointer to an OCI Helm chart in your own registry); see the report for the
upstream-versus-own-repo reasoning. The chart's OCI location is not decided.

## Image registry and chart metadata

The image default is still the template's `ghcr.io/openeverest/provider-kividb`
(`values.yaml`, `Makefile` `IMG`, `charts/provider-kividb/Makefile`), and
`Chart.yaml` `home`/`sources`/`maintainers` still name the OpenEverest
project. They change with the decision on where the provider is published
(e.g. `ghcr.io/kividbio/...` or `docker.io/kividb/...`). The e2e test loaded a
locally built image into kind, so nothing was pushed anywhere.

## Bundling the operator

Other providers' charts (provider-valkey, the quickstart's PostgreSQL one)
install their operator as a subchart, so one `helm install` (or one Hub click)
is enough. This chart does not yet: the operator is installed separately (the
e2e run used the 0.7.1 release asset). It could be a `dependencies:` entry on
`oci://ghcr.io/kividbio/kividb-operator-chart` 0.7.1 (pullable, checked), with
a condition so clusters that already run the operator can turn it off. Open:
bundle or not, and which operator version range a provider release supports.

## Volumes on delete

Deleting an Instance deletes the KividbCluster, and the operator's
StatefulSets keep their PVCs (Kubernetes' default retention). An Instance
created later with the same name in the same namespace gets the old volumes
back with their data (seen in the e2e run: a key written before the delete
was readable after the re-create). Options: keep as is (safe, but surprising
re-use), have `Cleanup` delete the PVCs once the KividbCluster is gone
(what most DBaaS do), or make it a provider/Instance parameter. Needs a
decision before the provider is offered to users.

## Commits

The Hub/upstream repos require DCO sign-off; these local commits are not
signed off (`Signed-off-by`), since no upstream submission was made.
