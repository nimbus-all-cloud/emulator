# Nimbus bug history

This maintainer-facing record captures user-visible regressions, their root
cause, correction, and permanent verification. It is intentionally kept in the
private repository documentation tree rather than published as product usage
documentation.

## 2026-10-15 — `NIMBUS_ADMIN_PASSWORD` silently ignored on existing databases

**Status:** fixed in the current post-1.1.0 source.

**Symptoms**

- Setting (or changing) `NIMBUS_ADMIN_PASSWORD` in `.env` and recreating the
  Compose container did not allow dashboard login: the `admin` password stayed
  whatever the first start had established.
- Nothing in the logs explained that the configured password had been ignored,
  so the deployment looked correctly configured while remaining inaccessible.

**Root cause**

`auth.Service.EnsureBootstrap` only acts when `auth_users` is empty — by
design, so restarts never clobber an operator-managed password. But the
non-empty path returned silently: a configured `NIMBUS_ADMIN_PASSWORD` was
dropped without any log, and there was no environment-based recovery for a
lost or never-read generated password. Any first start without the variable
(bootstrap generates a random password logged once) permanently locked out
operators who missed that single log line.

**Resolution**

- The non-empty-database path now logs an explicit WARN whenever
  `NIMBUS_ADMIN_PASSWORD` is set but ignored, including the remediation.
- New `NIMBUS_ADMIN_PASSWORD_RESET=1` opt-in: together with
  `NIMBUS_ADMIN_PASSWORD`, one restart applies the configured password to the
  existing `admin` account (logged at WARN); the reset flag without a
  configured password changes nothing.
- Compose passes the new variable through; `.env.example`, the emulator
  README, the core spec, and the quickstart document the bootstrap-only
  semantics and the reset workflow.

**Regression coverage**

- `TestBootstrapIgnoresConfiguredPasswordWithExistingUsers`: a restart with a
  different configured password keeps the original admin password and emits
  the actionable warning without disclosing the configured value.
- `TestBootstrapResetAppliesConfiguredPassword`: the reset opt-in applies the
  configured password (old one stops verifying), and the opt-in with an empty
  password is a no-op.
- Full `internal/auth` package suite passes with the new cases.

## 2026-09-10 — Dashboard provider creation returned 401

**Status:** fixed in the current post-1.0.1 source.

**Symptoms**

- Quick Create in Dashboard → Resources failed for AWS, Azure, and GCP.
- The browser usually displayed only `401 Unauthorized`; S3's REST-XML error
  was not decoded by the shared dashboard API client.
- At normal `INFO` verbosity, process logs did not explain the denial. DEBUG
  showed provider paths returning 401 but had an empty request ID.

**Root cause**

Authentication became the official Docker-image default, but the HTTP provider
guard still accepted only durable workspace API tokens and the embedded SDK
proxy credential. The dashboard correctly sent its signed user session as a
Bearer credential, but the provider guard rejected that session before the
normal provider inspector ran. Consequently, no correlated request ID or
actionable provider-authentication record was available.

**Resolution**

- Provider HTTP calls now accept a valid signed dashboard session from the
  Bearer header or same-origin session cookie. Workspace membership, role,
  service enablement, and token scope checks remain enforced.
- SDK traffic continues to use `X-Nimbus-Token`, preserving AWS SigV4 and other
  native cloud `Authorization` headers. An explicitly invalid
  `X-Nimbus-Token` cannot fall back to a browser cookie.
- The outer HTTP boundary now assigns and returns a request ID before routing.
  Safe 4xx summaries emit at WARN and 5xx summaries at ERROR.
- Provider authorization denials log method, path, provider, service, status,
  reason, remediation hint, credential source, principal, role, workspace, and
  request ID without logging credential values, queries, or bodies.
- Dashboard errors now decode JSON and provider REST-XML messages and include
  the response request ID for log correlation.

**Regression coverage**

- An authenticated full-stack test creates representative S3, Azure Blob, and
  GCS resources through the same signed Bearer/cookie sessions used by the
  dashboard.
- The test verifies an invalid explicit SDK token cannot fall back to a valid
  session cookie.
- Logging tests verify generated request IDs, WARN-level 4xx summaries,
  actionable auth-denial fields, and query/body secrecy.
- Dashboard tests verify session/workspace headers plus JSON and XML error
  rendering with request IDs.
