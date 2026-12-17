# typed: false
# frozen_string_literal: true

class Nimbus < Formula
  desc "Local AWS, Azure, and GCP multi-cloud emulator and testing toolchain"
  homepage "https://github.com/nimbus-all-cloud/emulator"
  license "Apache-2.0"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v1.2.1/nimbus_1.2.1_darwin-arm64.tar.gz"
      sha256 "4f8953ca4d41aecedd30f0d1a186e96c26aed8eaf9789c9bf86143cdc63ef8ad"

    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v1.2.1/nimbus_1.2.1_darwin-amd64.tar.gz"
      sha256 "5b05f003169c5f1e09508bcaca97f10627236b9b86ffd5654d3ac4f94ce32eac"

    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v1.2.1/nimbus_1.2.1_linux-arm64.tar.gz"
      sha256 "af94cd5129b04deb0d791cd8436a82f713603b1c8607e230b8207c1b4b20b33f"

    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-all-cloud/cli/releases/download/v1.2.1/nimbus_1.2.1_linux-amd64.tar.gz"
      sha256 "41eb1c2b547f3f28ed885f21738c2dc831f856be7db5bb2f228253fd8cf997a5"

    end
  end

  def install
    bin.install "nimbus"
  end

  test do
    system bin/"nimbus", "version"
  end
end
