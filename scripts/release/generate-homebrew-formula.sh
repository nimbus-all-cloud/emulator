#!/usr/bin/env bash
# Generate a Homebrew formula from a release SHA256SUMS file.
# Usage: generate-homebrew-formula.sh <version> <shasums-file> [output-file]
set -euo pipefail

version=${1:?usage: generate-homebrew-formula.sh <version> <shasums-file> [output-file]}
shasums_file=${2:?usage: generate-homebrew-formula.sh <version> <shasums-file> [output-file]}
output_file=${3:-distribution/homebrew/Formula/nimbus.rb}

mkdir -p "$(dirname "${output_file}")"

get_sha() {
  local pattern="$1"
  grep "${pattern}" "${shasums_file}" | awk '{print $1}'
}

sha_darwin_arm64=$(get_sha "nimbus_${version}_darwin_arm64.tar.gz")
sha_darwin_amd64=$(get_sha "nimbus_${version}_darwin_amd64.tar.gz")
sha_linux_arm64=$(get_sha "nimbus_${version}_linux_arm64.tar.gz")
sha_linux_amd64=$(get_sha "nimbus_${version}_linux_amd64.tar.gz")

cat << FORMULA > "${output_file}"
# typed: false
# frozen_string_literal: true

class Nimbus < Formula
  desc "Local AWS, Azure, and GCP multi-cloud emulator and testing toolchain"
  homepage "https://github.com/nimbus-all-cloud/emulator"
  version "${version}"
  license "Apache-2.0"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v#{version}/nimbus_#{version}_darwin_arm64.tar.gz"
      sha256 "${sha_darwin_arm64}"

      def install
        bin.install "nimbus"
      end
    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v#{version}/nimbus_#{version}_darwin_amd64.tar.gz"
      sha256 "${sha_darwin_amd64}"

      def install
        bin.install "nimbus"
      end
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v#{version}/nimbus_#{version}_linux_arm64.tar.gz"
      sha256 "${sha_linux_arm64}"

      def install
        bin.install "nimbus"
      end
    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v#{version}/nimbus_#{version}_linux_amd64.tar.gz"
      sha256 "${sha_linux_amd64}"

      def install
        bin.install "nimbus"
      end
    end
  end

  test do
    system "#{bin}/nimbus", "version"
  end
end
FORMULA

echo "Generated Homebrew formula at ${output_file}"
