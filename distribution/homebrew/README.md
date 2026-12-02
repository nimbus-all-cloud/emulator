# Homebrew Tap for Nimbus CLI

This directory contains the Homebrew formula template and generation script for
distributing `nimbus` and `nimbus-server` via `brew install nimbus-emulator/tap/nimbus`.

## Target Repository
- Repository: `github.com/nimbus-emulator/homebrew-tap`
- Formula path in tap: `Formula/nimbus.rb`

## Automation
The release workflow runs `scripts/release/generate-homebrew-formula.sh <version> <shasums-file>`
to generate the Ruby formula matching the release tarball checksums.
