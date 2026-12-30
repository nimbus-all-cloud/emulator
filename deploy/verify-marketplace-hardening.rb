#!/usr/bin/env ruby
# frozen_string_literal: true

require "open3"
require "yaml"

ROOT = __dir__
CHART = File.join(ROOT, "helm", "nimbus")
PROFILE = File.join(CHART, "values-marketplace-hardened.yaml")

def documents(*arguments)
  stdout, stderr, status = Open3.capture3("helm", "template", "nimbus", CHART, *arguments)
  raise "helm template failed: #{stderr}" unless status.success?

  YAML.load_stream(stdout).compact
end

def deployment(documents)
  documents.find { |document| document["kind"] == "Deployment" && document.dig("metadata", "name") == "nimbus" }
end

def check(condition, message)
  raise message unless condition
end

def nimbus_container(deployment)
  deployment.dig("spec", "template", "spec", "containers").find { |item| item["name"] == "nimbus" }
end

def check_security(deployment, hardened)
  pod = deployment.dig("spec", "template", "spec")
  container = nimbus_container(deployment)
  check(container.dig("securityContext", "allowPrivilegeEscalation") == false, "privilege escalation is not disabled")
  check(container.dig("securityContext", "capabilities", "drop") == ["ALL"], "all capabilities are not dropped")
  check(!container.dig("securityContext", "privileged"), "privileged mode is enabled")
  check(!container.dig("securityContext", "capabilities", "add")&.any?, "capabilities are added")
  if hardened
    check(pod["runtimeClassName"] == "runsc", "hardened profile does not select runsc")
    check(pod.dig("securityContext", "seccompProfile", "type") == "RuntimeDefault", "RuntimeDefault is missing")
  else
    check(!pod.key?("runtimeClassName"), "default unexpectedly selects a runtime class")
    check(!pod.fetch("securityContext").key?("seccompProfile"), "default unexpectedly selects seccomp")
  end
end

begin
  default_documents = documents
  check_security(deployment(default_documents), false)
  check(default_documents.none? { |document| ["RuntimeClass", "DaemonSet"].include?(document["kind"]) }, "default renders runtime provisioning")

  hardened_documents = documents("--values", PROFILE)
  check_security(deployment(hardened_documents), true)
  check(hardened_documents.none? { |document| ["RuntimeClass", "DaemonSet"].include?(document["kind"]) }, "hardened profile renders runtime provisioning")

  mirror_arguments = [
    "--values", PROFILE,
    "--set", "marketplace.providerMirror=file:///mnt/provider-mirror",
    "--set", "marketplace.providerLockFile=/mnt/provider-config/.terraform.lock.hcl",
    "--set", "extraVolumes[0].name=provider-mirror",
    "--set", "extraVolumes[0].hostPath.path=/srv/provider-mirror",
    "--set", "extraVolumes[1].name=provider-config",
    "--set", "extraVolumes[1].hostPath.path=/srv/provider-config",
    "--set", "extraVolumeMounts[0].name=provider-mirror",
    "--set", "extraVolumeMounts[0].mountPath=/mnt/provider-mirror",
    "--set", "extraVolumeMounts[0].readOnly=true",
    "--set", "extraVolumeMounts[1].name=provider-config",
    "--set", "extraVolumeMounts[1].mountPath=/mnt/provider-config",
    "--set", "extraVolumeMounts[1].readOnly=true",
  ]
  mirror_deployment = deployment(documents(*mirror_arguments))
  check_security(mirror_deployment, true)
  environment = nimbus_container(mirror_deployment).fetch("env").to_h { |entry| [entry["name"], entry["value"]] }
  check(environment["NIMBUS_MARKETPLACE_PROVIDER_MIRROR"] == "file:///mnt/provider-mirror", "filesystem mirror environment is missing")
  check(environment["NIMBUS_MARKETPLACE_PROVIDER_LOCK"] == "/mnt/provider-config/.terraform.lock.hcl", "provider lock environment is missing")
  mounts = nimbus_container(mirror_deployment).fetch("volumeMounts")
  check(mounts.count { |mount| mount["readOnly"] && mount["mountPath"]&.start_with?("/mnt/provider-") } == 2, "mirror/lock generic mounts are not read-only")

  _, stderr, status = Open3.capture3("helm", "template", "nimbus", CHART, "--set", "marketplace.providerMirror=https://mirror.example/providers")
  check(!status.success? && stderr.include?("marketplace.providerMirror requires marketplace.providerLockFile"), "mirror without lock was accepted")

  raw = YAML.load_file(File.join(ROOT, "k8s", "deployment-marketplace-hardened.yaml"))
  check_security(raw, true)

  %w[podSecurityContext securityContext].each do |key|
    _, stderr, status = Open3.capture3(
      "helm", "template", "nimbus", CHART, "--values", PROFILE,
      "--set", "#{key}.seccompProfile.type=Unconfined"
    )
    check(!status.success? && stderr.include?("requires #{key}.seccompProfile.type=RuntimeDefault"), "inconsistent #{key} seccomp was accepted")
  end

  puts "Marketplace hardened deployment static checks passed"
rescue StandardError => error
  warn error.message
  exit 1
end
