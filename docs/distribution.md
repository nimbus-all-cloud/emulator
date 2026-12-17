# Distribution

Nimbus 1.2.1 uses separate release owners for the CLI, emulator images, and
Terraform provider. The supported public coordinates are under
`nimbus-all-cloud`.

## CLI and Homebrew

The CLI project publishes Linux/macOS amd64/arm64 archives and `SHA256SUMS` at
<https://github.com/nimbus-all-cloud/cli/releases/tag/v1.2.1>.

The public tap is <https://github.com/nimbus-all-cloud/homebrew-tap>. Install
and test with:

```bash
brew install nimbus-all-cloud/tap/nimbus
brew test nimbus-all-cloud/tap/nimbus
```

`scripts/release/generate-homebrew-formula.sh <version> <SHA256SUMS>` renders
`distribution/homebrew/Formula/nimbus.rb` from the published CLI checksums. A
CLI release copies that formula to `Formula/nimbus.rb` in the tap; every update
must pass `brew audit --strict nimbus-all-cloud/tap/nimbus`, installation, and
`brew test` before the release is announced.

## Terraform Registry provider

The public registry source repository is
<https://github.com/nimbus-all-cloud/terraform-provider-nimbus>, mirrored from
the maintainer-owned `nimbus-all-cloud/provider` repository. The canonical
Terraform source address is `nimbus-all-cloud/nimbus`.

The mirror retains GoReleaser and `.github/workflows/release.yml`. Its
`GPG_PRIVATE_KEY` and `GPG_FINGERPRINT` Actions secrets hold the dedicated
Nimbus release-signing identity. Registry releases require the ZIP assets,
`SHA256SUMS`, detached `SHA256SUMS.sig`, and registry manifest produced by that
workflow. Cosign checksum bundles are a fallback for direct GitHub downloads;
they do not replace the GPG signature required for Registry publication.

The release owner is the provider maintainer. The Registry namespace and public
GPG key are claimed through <https://registry.terraform.io> using the GitHub
account that owns the mirror. Publication is complete only when the provider
version and GPG signature are visible and verifiable in the Registry.

## Containers: GHCR only

The supported container registry is GitHub Container Registry:

- `ghcr.io/nimbus-all-cloud/emulator`
- `ghcr.io/nimbus-all-cloud/operator`

Docker Hub dual publishing is not enabled. The release workflow accepts image
repository overrides for controlled staging, while supported installation
documentation always uses these GHCR coordinates and immutable signed digests.

## Terratest

External Go tests can import `github.com/nimbus-all-cloud/emulator/terratest`
at the matching emulator version and run against a separately started Nimbus
container. `scripts/verify-terratest-example.sh` demonstrates this path.
