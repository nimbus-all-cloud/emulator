# Nimbus operational dashboard

This package is the authenticated dashboard embedded in the all-in-one Nimbus
emulator image. It is distinct from the public landing page in `apps/site` and
must not contain public documentation pages.

For local UI development, start the emulator gateway on port `1704`, then run:

```bash
npm ci
npm test
npm run dev
```

Vite serves <http://localhost:5173> and proxies admin/provider requests to
<http://localhost:1704>. `npm run build` writes `dist/`; the emulator
Dockerfile builds and tests these assets before compiling them into the Go
binary through `dashboard/embed.go`.

The dashboard is enabled by default. `NIMBUS_DASHBOARD_ENABLED=0` provides a
recovery/headless runtime without changing authorization or API behavior.
