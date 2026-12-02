# typed: false
# frozen_string_literal: true

class Nimbus < Formula
  desc "Local AWS, Azure, and GCP multi-cloud emulator and testing toolchain"
  homepage "https://github.com/nimbus-emulator/nimbus"
  version "1.2.0"
  license "Apache-2.0"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/nimbus-emulator/nimbus/releases/download/v#{version}/nimbus_#{version}_darwin_arm64.tar.gz"
      sha256 "6f2e9ca1aba78bff389883a6c68db96379282675a08d04656f8c4a16b793c09d"

      def install
        bin.install "nimbus"
        bin.install "nimbus-server"
      end
    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-emulator/nimbus/releases/download/v#{version}/nimbus_#{version}_darwin_amd64.tar.gz"
      sha256 "947d5fb20e2eec22c0df622d1f4af5a3f55f4a91472543dc34619e81d2fd37e1"

      def install
        bin.install "nimbus"
        bin.install "nimbus-server"
      end
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/nimbus-emulator/nimbus/releases/download/v#{version}/nimbus_#{version}_linux_arm64.tar.gz"
      sha256 "7ae723c510453c84e5dfd0fa15bc2586ded7cef18840c5a892b517e238bce1db"

      def install
        bin.install "nimbus"
        bin.install "nimbus-server"
      end
    end
    if Hardware::CPU.intel?
      url "https://github.com/nimbus-emulator/nimbus/releases/download/v#{version}/nimbus_#{version}_linux_amd64.tar.gz"
      sha256 "8abec88a7008fd6f19dedd1ba303e0386b3c00ea5e2be155f481e807620930f8"

      def install
        bin.install "nimbus"
        bin.install "nimbus-server"
      end
    end
  end

  test do
    system "#{bin}/nimbus", "version"
  end
end
