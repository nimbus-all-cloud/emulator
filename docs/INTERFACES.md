# Feature-delivery interfaces

Nimbus evaluates the sole `dashboard` feature through Flagsmith OSS by default (ADR 0002). If no environment SDK key is configured, startup safely uses the environment gate. The backend-polled value controls presentation only, never authentication, administration, providers, licensing, or correctness.

| Variable | Default | Semantics |
| --- | --- | --- |
| `NIMBUS_DASHBOARD_ENABLED` | `1` | Local fallback and initial value. Accepts `1`, `true`, `yes`, `on`, `0`, `false`, `no`, and `off`, case-insensitively with surrounding whitespace; other values fail startup. |
| `NIMBUS_FLAGSMITH_ENABLED` | `1` | Enables Flagsmith polling using the same boolean values and errors. Set `0` for environment-only delivery. |
| `NIMBUS_FLAGSMITH_SERVER_KEY` | empty | Flagsmith server environment key. Empty retains the environment fallback without failing startup; unnecessary when disabled. |
| `NIMBUS_FLAGSMITH_URL` | `https://edge.api.flagsmith.com/api/v1` | Flagsmith API base URL, accepted with or without `/api/v1`. |
| `NIMBUS_FLAGSMITH_POLL_INTERVAL` | `30s` | Positive Go duration between completed polling attempts. |
| `NIMBUS_FLAGSMITH_TIMEOUT` | `5s` | Positive Go duration bounding each HTTP request. Responses are limited to 1 MiB. |

The Flagsmith feature name is exactly `dashboard`. Before the first valid response Nimbus uses its environment snapshot. A valid response updates recognized feature names only; unknown names are ignored and missing known flags retain their cached values. Subsequent request, HTTP, decoding, size-limit, and timeout failures retain the last-known-good value. Changes appear on later web UI requests without rebuilding or restarting Nimbus.
