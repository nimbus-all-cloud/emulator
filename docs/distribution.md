# Distribution beyond GHCR

Maintainer runbook for publishing Nimbus artifacts outside the container
registry. Status legend: **done** means automated in CI; **pending** means the
repo side is ready (or scoped) but an external account decision or click is
required. Nothing here is claimed publicly until its status is done (see
`docs/public-documentation-policy.md`).

## CLI binaries — done

`scripts/release/build-cli-binaries.sh` builds `nimbus` + `nimbus-server` for
linux/darwin × amd64/arm64 and `release.yml` attaches signed tarballs to each
GitHub release. See `docs/container-release.md` ("Publish workflow") and the
README "Prebuilt binaries" section.

## Terraform Registry provider — pending maintainer action

`apps/provider` (`terraform-provider-nimbus`) currently installs via CLI dev
overrides or a filesystem mirror. Publishing to
`registry.terraform.io/providers/nimbus-emulator/nimbus` requires:

1. **Dedicated repository.** The Terraform Registry only indexes GitHub
   repositories named `terraform-provider-*`. The provider must move (or be
   mirrored on tag) from `apps/provider` to a public
   `nimbus-emulator/terraform-provider-nimbus` repository. Decision needed:
   move (clean imports, simpler releases) vs. mirror (keeps the monorepo).
2. **GPG signing key.** Generate a release-signing key
   (`gpg --full-generate-key`, RSA 4096), export the ASCII-armored private key
   into the provider repository as the `GPG_PRIVATE_KEY` Actions secret, and
   add the public key to the registry when claiming the namespace. Keep the
   passphrase in `PASSPHRASE` if set.
3. **Release workflow.** The registry expects GitHub release assets named
   `terraform-provider-nimbus_<version>_<os>_<arch>.zip`, a
   `terraform-provider-nimbus_<version>_SHA256SUMS` file, and
   `terraform-provider-nimbus_<version>_SHA256SUMS.sig` (detached GPG
   signature), plus a `terraform-registry-manifest.json`. The upstream
   scaffolding uses GoReleaser for this; a hand-rolled workflow mirroring
   `scripts/release/build-cli-binaries.sh` is equally valid — either way,
   keep the asset layout exact or indexing silently fails.
4. **Claim the namespace.** In the registry UI: sign in with GitHub, publish
   the provider from the `terraform-provider-nimbus` repository, and add the
   GPG public key. Every subsequent `v*` tag with valid assets is indexed
   automatically.
5. **Docs.** Registry pages render `docs/` and `templates/` from the provider
   repository; port the relevant sections of `apps/provider/README.md` and
   `apps/site/docs/terraform-provider.md`. After the first indexed release,
   remove the "Pre-registry address" note from both and switch install
   examples to the registry source address.

## nimbus-terratest as a public Go module — pending refactor

`apps/emulator/terratest` is importable only inside this repository because
`instance.go` imports `nimbus/internal/app`, `nimbus/internal/db`, and
`nimbus/internal/gateway`; Go forbids importing another module's `internal/`
tree, so `go get github.com/nimbus-emulator/nimbus/terratest` fails for
external users. Publishing it as a usable module requires:

1. Define the public surface in `terratest` (instance lifecycle, request
   helpers, snapshots, JUnit output) without referencing `internal/` types.
2. Move the minimal server-bootstrap pieces it needs out of `internal/` into
   a public package (candidate: a new `apps/emulator/serverkit` that both
   `cmd/server` and `terratest` consume), keeping behavior identical.
3. Re-point `examples/terratest` and `apps/emulator/terratest/INTEGRATION.md`
   at the public import path and add an external-consumer compile test (a
   module outside the repo that `go get`s the pinned commit) to CI.
4. Tag the module per Go multi-module rules
   (`apps/emulator/terratest/vX.Y.Z` tags or a separate repository).

External Terratest users can run their Go suite against a separately started
emulator container (`scripts/verify-terratest-example.sh` demonstrates this)
or vendor the package until the public module refactor is complete.

## OS package managers — pending decision

Homebrew (`brew install nimbus`) needs a tap repository
(`nimbus-emulator/homebrew-tap`) with a formula pointing at the release
tarballs and their SHA256SUMS; Scoop and Chocolatey need equivalent manifest
repositories. Blocked on the same question as the provider mirror: which
distribution repositories should exist under the `nimbus-emulator` org. Once
the tap repository exists, wiring is a small addition to
`scripts/release/build-cli-binaries.sh` (render formula with the release
checksums and push to the tap on tag).
