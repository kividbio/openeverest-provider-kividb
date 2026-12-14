# Decisions left to the maintainer

## Licence (deliberately not chosen)

There is no LICENSE file: the scaffold's Apache-2.0 LICENSE was left out on
purpose. The scaffold also mentions Apache-2.0 in two places that must change
with the decision: the licence badge/section in the template README (already
replaced) and the image label `org.opencontainers.image.licenses=Apache-2.0` in
`.github/workflows/build.yaml`. The Hub formula (see below) requires an SPDX id.

Facts for the decision:
- KiviDB itself is AGPLv3; kividb-operator is Apache-2.0 (its LICENSE).
- Every OpenEverest provider checked (provider-valkey, provider-example) and
  the OpenEverest core are Apache-2.0. This provider imports kividb-operator's
  API types (Apache-2.0) and the OpenEverest runtime (Apache-2.0).
- Upstream OpenEverest contributions need a DCO sign-off (`git commit -s`) and
  are under the project's licence (Apache-2.0).

## Module path, repository name, visibility

Placeholders used: Go module `github.com/kividbio/openeverest-provider-kividb`,
chart/image/project name `provider-kividb`, provider name `kividb`. The SDK
convention is `provider-<name>`. Nothing was pushed or created on GitHub.

## Where it is published

Third-party providers install from the OpenEverest Hub by an extension formula
(a pointer to an OCI Helm chart in your own registry); see the report for the
upstream-versus-own-repo reasoning. The chart's OCI location is not decided.

## Commits

The Hub/upstream repos require DCO sign-off; these local commits are not
signed off (`Signed-off-by`), since no upstream submission was made.
