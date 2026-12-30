# Nimbus — all-in-one unified cloud-provider emulator.
# The operational dashboard is tested, built, and embedded into the same
# server binary that exposes the cloud and admin APIs.

# ── Stage 1: embedded dashboard build ────────────────────────────────────────
FROM node:22-alpine3.24 AS dashboard
WORKDIR /build/dashboard
COPY dashboard/ ./
RUN npm ci --no-audit --no-fund && npm test && npm run build

# ── Stage 2: Go server build ─────────────────────────────────────────────────
# Go 1.27.2 carries the standard-library security fixes required by the 1.1.x
# line. Pin the patch release so local and CI binaries use the same compiler.
FROM golang:1.27.2-alpine AS server
WORKDIR /build
RUN apk add --no-cache upx
COPY go.mod go.sum ./
RUN go mod download
COPY VERSION ./VERSION
COPY api/ ./api/
COPY cmd/ ./cmd/
COPY pkg/ ./pkg/
COPY sdk/ ./sdk/
COPY serverkit/ ./serverkit/
COPY dashboard/embed.go ./dashboard/embed.go
COPY --from=dashboard /build/dashboard/dist ./dashboard/dist
RUN VERSION="$(cat VERSION)" && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags="-s -w -X github.com/nimbus-all-cloud/emulator/pkg/version.Current=${VERSION}" \
      -o /out/nimbus-server ./cmd/server && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
      -o /out/nimbus-proxy ./cmd/proxy && \
    upx -q /out/nimbus-server /out/nimbus-proxy

# Both marketplace validation engines ship in the image. OpenTofu is MPL-2.0
# and Terraform 1.16.3 is BUSL-1.1; Terraform is bundled per maintainer
# decision for non-competing use, keeping the public Nimbus image
# redistributable. Terratest receives a `terraform` compatibility command in
# the final stage that keeps pointing at `tofu`.
FROM ghcr.io/opentofu/opentofu:1.13.11-minimal AS opentofu

FROM alpine:3.24 AS opentofu-packed
COPY --from=opentofu /usr/local/bin/tofu /tofu
RUN apk add --no-cache upx && upx -q /tofu

# Terragrunt powers the built-in, plan/validate-only stack adapter. Both
# architecture artifacts are pinned to the upstream immutable v1.1.4 release
# and checked against its published SHA256SUMS values before installation.
FROM alpine:3.24 AS terragrunt
ARG TARGETARCH
ARG TERRAGRUNT_VERSION=v1.1.4
RUN apk add --no-cache ca-certificates wget upx && \
    case "$TARGETARCH" in \
      amd64) TERRAGRUNT_SHA256=a2640da8455fa5f3671167e6373832b0907b9dc972dd01c2093cc7808934e158 ;; \
      arm64) TERRAGRUNT_SHA256=c65d1897446590ebb3c695835cc956c12c5374a9add8312517c83c9fd7a1c06b ;; \
      *) echo "unsupported Terragrunt architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    wget -q -O /terragrunt "https://github.com/gruntwork-io/terragrunt/releases/download/${TERRAGRUNT_VERSION}/terragrunt_linux_${TARGETARCH}" && \
    echo "${TERRAGRUNT_SHA256}  /terragrunt" | sha256sum -c - && \
    chmod 0755 /terragrunt && \
    upx -q /terragrunt

# HashiCorp Terraform is bundled as the default marketplace validation
# engine. Both architecture artifacts are pinned to the upstream 1.16.3
# release and checked against the recorded SHA256 values before installation.
FROM alpine:3.24 AS terraform
ARG TARGETARCH
ARG TERRAFORM_VERSION=1.16.3
RUN apk add --no-cache ca-certificates wget unzip upx && \
    case "$TARGETARCH" in \
      amd64) TERRAFORM_SHA256=093b6ae9a2228af5029c41606bc96eb583553528aad1bfe7e0b4d62fc91e25d8 ;; \
      arm64) TERRAFORM_SHA256=b6b293550af7a6a7ffd867a04900ce161db86ec9407b234a636c2adbae2ca9f0 ;; \
      *) echo "unsupported Terraform architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    wget -q -O /terraform.zip "https://releases.hashicorp.com/terraform/${TERRAFORM_VERSION}/terraform_${TERRAFORM_VERSION}_linux_${TARGETARCH}.zip" && \
    echo "${TERRAFORM_SHA256}  /terraform.zip" | sha256sum -c - && \
    unzip -o /terraform.zip terraform -d / && \
    chmod 0755 /terraform && \
    rm /terraform.zip && \
    upx -q /terraform

# ── Optional verification target ─────────────────────────────────────────────
# Run with: docker build --target test .
# This uses the pinned container toolchain without adding test layers to the
# production image.
FROM server AS test
COPY tests/ ./tests/
COPY terratest/ ./terratest/
RUN apk add --no-cache bash bubblewrap busybox ca-certificates git openssh-client slirp4netns nftables
RUN go test ./...

# ── Stage 3: emulator runtime ────────────────────────────────────────────────
# alpine:3.24 is a multi-arch official image (linux/amd64 + linux/arm64).
FROM alpine:3.24 AS runtime
# Git and the OpenSSH client are required by Terraform Registry modules used
# during Marketplace validation. The sandbox binds this toolchain read-only.
RUN apk upgrade --no-cache && \
    apk add --no-cache bash bubblewrap ca-certificates git openssh-client tzdata \
        slirp4netns=1.3.3-r0 nftables=1.1.6-r1 && \
    git --version && \
    adduser -D -u 10001 nimbus
COPY --from=server /out/nimbus-server /app/nimbus-server
COPY --from=server /out/nimbus-proxy /app/nimbus-proxy
COPY --from=opentofu-packed /tofu /usr/local/bin/tofu
COPY --from=terraform /terraform /opt/nimbus-tools/terraform
COPY --from=terragrunt /terragrunt /usr/local/bin/terragrunt
COPY scripts/docker-entrypoint.sh /app/docker-entrypoint.sh
COPY THIRD_PARTY_NOTICES.md /usr/share/doc/nimbus/THIRD_PARTY_NOTICES.md
# SQLite needs a writable parent directory; ensure it is owned by the
# unprivileged runtime user so bind mounts and anonymous volumes work.
RUN chmod 0755 /app/docker-entrypoint.sh && \
    mkdir -p /app/data /workspace && \
    chown -R nimbus:nimbus /app/data /workspace
# The emulator serves the dashboard by default. The feature switch remains
# available for recovery runs without changing provider/admin APIs.
ENV PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin \
    PORT=1704 \
    SQLITE_PATH=/app/data/nimbus.db \
    PERSIST_STATE=1 \
    NIMBUS_LOG_LEVEL=INFO \
    NIMBUS_DASHBOARD_ENABLED=1 \
    NIMBUS_MARKETPLACE_DEFAULT_ENGINE=terraform \
    NIMBUS_HASHICORP_TERRAFORM_BIN=/opt/nimbus-tools/terraform \
    TF_IN_AUTOMATION=1 \
    CHECKPOINT_DISABLE=1 \
    GIT_TERMINAL_PROMPT=0 \
    NIMBUS_PROXY_LISTEN=0.0.0.0:1705 \
    NIMBUS_PROXY_WORKSPACE=default
VOLUME ["/app/data"]
EXPOSE 1704 1705
USER nimbus
WORKDIR /workspace
ENTRYPOINT ["/app/docker-entrypoint.sh"]
