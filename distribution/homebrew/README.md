# Nimbus Homebrew tap

The public tap is <https://github.com/nimbus-all-cloud/homebrew-tap>.

```bash
brew install nimbus-all-cloud/tap/nimbus
nimbus version
```

The formula installs the `nimbus` CLI from the published multi-platform
archives at <https://github.com/nimbus-all-cloud/cli/releases>.

Maintainers regenerate `Formula/nimbus.rb` from the emulator repository with:

```bash
scripts/release/generate-homebrew-formula.sh 1.2.1 SHA256SUMS
```

Copy the result to the tap's `Formula/nimbus.rb`, then verify it with
`brew audit --strict nimbus-all-cloud/tap/nimbus`, a clean installation, and
`brew test nimbus-all-cloud/tap/nimbus` before publishing an update.
