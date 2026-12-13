.DEFAULT_GOAL := help

.PHONY: help setup setup-dashboard test-dashboard build-dashboard dev-dashboard \
	test test-race vet fmt-check build dev \
	test-operator build-operator compose-check helm-check manifests-check \
	layout-check docs-check version-check docker-build docker-build-operator docker-verify nx-verify verify \
	release release-hardening release-harderning

help:
	@echo "	########  Nimbus Emulator targets ########"
	@echo "  setup-dashboard  		Install dashboard npm dependencies"
	@echo "  test-dashboard   		Run dashboard tests"
	@echo "  build-dashboard  		Build dashboard production bundle"
	@echo "  test             		Run Go emulator tests"
	@echo "  test-race        		Run race-detector tests on core packages"
	@echo "  vet              		Run go vet across emulator and operator"
	@echo "  fmt-check        		Check Go formatting"
	@echo "  build            		Build all Go packages"
	@echo "  dev              		Run nimbus-server locally (go run ./cmd/server)"
	@echo "  compose-check    		Validate Compose files"
	@echo "  helm-check       		Lint and template Helm chart"
	@echo "  manifests-check  		Validate Kubernetes YAML manifests"
	@echo "  layout-check     		Verify repository layout contract"
	@echo "  docs-check       		Validate local Markdown links"
	@echo "  version-check    		Verify release version surfaces"
	@echo "  docker-build          	Build local emulator Docker image"
	@echo "  docker-build-operator 	Build local operator Docker image"
	@echo "  docker-verify         	Run container smoke checks"
	@echo "  nx-verify             	Run verification via Nx workspace"
	@echo "  verify                	Run full emulator verification suite"
	@echo "  release               	Verify and publish multi-arch images to GHCR via Nx"
	@echo "  release-hardening 		Run race-detector and container hardening checks"
	@echo "  publish-emulator  build and publish only the emulator multi-arch image to GHCR"

NX := npx nx
setup:
	npm ci --no-audit --no-fund
	npm --prefix dashboard ci --no-audit --no-fund

setup-dashboard:
	npm --prefix dashboard ci --no-audit --no-fund

test-dashboard:
	npm --prefix dashboard test

build-dashboard:
	@test -d dashboard/node_modules || $(MAKE) setup-dashboard
	npm --prefix dashboard run build

test:
	env -u NIMBUS_AUTH go test -count=1 -p 1 -parallel 1 ./...

test-race:
	env -u NIMBUS_AUTH go test -race ./pkg/app ./pkg/adminapi ./pkg/terraform ./pkg/dockerx

vet:
	go vet ./...
	cd deploy/operator && go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || { echo "unformatted files:"; gofmt -l .; exit 1; }
	@cd deploy/operator && test -z "$$(gofmt -l .)" || { echo "unformatted operator files:"; gofmt -l .; exit 1; }

build: build-dashboard
	go build ./...

dev: build-dashboard
	go run ./cmd/server

test-operator:
	cd deploy/operator && go test -count=1 ./...

build-operator:
	cd deploy/operator && go build ./...

compose-check:
	docker compose -f compose.yaml --profile postgres config --quiet
	NIMBUS_MARKETPLACE_CATALOG_HOST_DIR=/tmp docker compose -f compose.yaml -f compose.catalog.yaml config --quiet
	NIMBUS_HASHICORP_TERRAFORM_HOST_BIN=/tmp/nimbus-terraform docker compose -f compose.yaml -f compose.terraform.yaml config --quiet
	docker compose -f tests/compose/ha.yaml config --quiet
	docker compose -f deploy/observability/docker-compose.obs.yml config --quiet
	NIMBUS_VERSION=$$(tr -d '[:space:]' < VERSION) NIMBUS_LICENSE_FILE=/tmp/nimbus-license.json docker compose -f distribution/airgap/compose.yaml config --quiet

helm-check:
	helm lint deploy/helm/nimbus
	helm template nimbus deploy/helm/nimbus >/dev/null

manifests-check:
	ruby scripts/ci/verify-kubernetes-yaml.rb deploy/k8s/*.yaml deploy/operator/manifests/*.yaml

layout-check:
	bash scripts/ci/verify-layout.sh

docs-check:
	node scripts/ci/check-markdown-links.mjs

version-check:
	bash scripts/release/verify-version.sh

docker-build:
	bash scripts/nx/build-emulator.sh local

docker-build-operator:
	docker build -t nimbus/operator:$$(tr -d '[:space:]' < VERSION) -t nimbus/operator:dev deploy/operator

docker-verify:
	bash scripts/nx/verify-emulator.sh nimbus/emulator:dev

nx-verify:
	npx nx run emulator:verify

verify: fmt-check vet build test test-operator build-operator test-dashboard build-dashboard version-check layout-check manifests-check helm-check compose-check docs-check

release: nx-verify
	npx nx run emulator:publish

release-hardening: test-race docker-build docker-verify

release-harderning: release-hardening

publish-emulator:
	$(NX) run emulator:publish
