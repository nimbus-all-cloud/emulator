#!/usr/bin/env ruby
# frozen_string_literal: true

require "yaml"

failures = []

ARGV.each do |path|
  begin
    documents = YAML.load_stream(File.read(path))
    documents.each_with_index do |document, index|
      next if document.nil?

      unless document.is_a?(Hash) && document["apiVersion"].to_s != "" &&
             document["kind"].to_s != "" && document.dig("metadata", "name").to_s != ""
        failures << "#{path} document #{index + 1}: missing apiVersion, kind, or metadata.name"
      end
    end
  rescue StandardError => e
    failures << "#{path}: #{e.message}"
  end
end

unless failures.empty?
  warn "invalid Kubernetes YAML:"
  failures.each { |failure| warn "  #{failure}" }
  exit 1
end

puts "Kubernetes YAML structure is valid"
