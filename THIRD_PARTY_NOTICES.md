# Nimbus emulator image — third-party notices

The Nimbus emulator image includes the following third-party assets and
developer tools. The toolchain components let
`docker run ghcr.io/nimbus-emulator/emulator test ...` execute Terraform/Terratest
suites without a host installation.

## Cloud-provider service icons

- Catalog and SVG source: <https://datadef.io/icons> (retrieved 2026-09-10)
- AWS asset guidance: <https://aws.amazon.com/architecture/icons/>
- Microsoft Azure asset guidance: <https://learn.microsoft.com/en-us/azure/architecture/icons/>
- Google Cloud asset library: <https://cloud.google.com/icons>

The dashboard bundles selected AWS, Microsoft Azure, and Google Cloud service
SVGs from DataDef under `/service-icons/`; it makes no runtime request to
DataDef. These names, product icons, and trademarks belong to their respective
owners. Nimbus uses them only to identify the cloud services represented in
the Services inventory and does not imply sponsorship, affiliation, or
endorsement.

The source SVG color, geometry, and aspect ratio are preserved, and the service
name remains adjacent to each icon. Where DataDef's current provider pack has
no separate mark for a newer or variant API, Nimbus reuses the closest official
service or product-family mark. Use and redistribution remain subject to each
provider's applicable trademark and asset guidelines linked above.

## HashiCorp Terraform 1.16.3

- Project: <https://github.com/hashicorp/terraform>
- Pinned release: <https://releases.hashicorp.com/terraform/1.16.3/>
- License: Business Source License 1.1 (BUSL-1.1)
- License text: <https://github.com/hashicorp/terraform/blob/v1.16.3/LICENSE>

Nimbus downloads the upstream `linux/amd64` or `linux/arm64` zip during the
image build, verifies it against the recorded SHA-256 checksum, and installs
the executable at `/opt/nimbus-tools/terraform` as the default Module
Marketplace validation engine. Nimbus bundles it per maintainer decision for
non-competing use under the BUSL-1.1 grant. Operators may override the bundled
binary with their own verified executable via `NIMBUS_HASHICORP_TERRAFORM_BIN`.
HashiCorp, Terraform, and the Terraform logo are trademarks of HashiCorp;
HashiCorp does not sponsor or endorse Nimbus.

## OpenTofu 1.12.6

- Project: <https://github.com/opentofu/opentofu>
- Pinned source: <https://github.com/opentofu/opentofu/tree/v1.12.6>
- License: Mozilla Public License 2.0 (MPL-2.0)
- License text: <https://www.mozilla.org/MPL/2.0/>

Nimbus does not modify OpenTofu. The executable is exposed as `tofu` and as a
`terraform` compatibility command because Terratest invokes that executable
name by default; the marketplace Terraform engine instead uses the bundled
binary at `/opt/nimbus-tools/terraform`. OpenTofu and Terraform are separate
projects; HashiCorp does not sponsor or endorse this compatibility alias.

## Terragrunt 1.1.4

- Project: <https://github.com/gruntwork-io/terragrunt>
- Pinned release: <https://github.com/gruntwork-io/terragrunt/releases/tag/v1.1.4>
- License: MIT

Nimbus downloads the upstream `linux/amd64` or `linux/arm64` executable during
the image build and verifies it against the immutable release's published
SHA-256 checksum. Nimbus's adapter exposes only `plan` and `validate`; it does
not add an apply or destroy path. Terragrunt is a Gruntwork project and is not
sponsored or endorsed by Nimbus.

## Go toolchain 1.27.1

- Project: <https://go.dev/>
- Source and downloads: <https://go.dev/dl/>
- License: BSD 3-Clause

The complete Go license and supporting legal files remain in the bundled
`/usr/local/go` distribution.

## Alpine Linux packages

The runtime also installs Alpine Linux, Bash, Git, OpenSSH client, CA
certificates, and timezone data from Alpine's package repositories. Package
metadata and applicable license identifiers remain available through
`apk info` in the image.

Terratest itself is not copied into the image. A user's Go module selects and
downloads its Terratest version under that project's own dependency policy.
