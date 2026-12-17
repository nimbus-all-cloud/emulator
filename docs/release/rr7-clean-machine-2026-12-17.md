# RR-7 clean-machine validation — 2026-12-17

PASS: pulled `ghcr.io/nimbus-all-cloud/emulator@sha256:53cb1f974133bb6e7e7d259dc4124cd8803cce0ae7d5facd3332c554b3f7ad9a` into a fresh container and named volume on isolated ports 1714/1715.

PASS: `scripts/verify-runtime-smoke.sh` completed against version 1.2.1; output is in `rr7-clean-runtime-2026-12-17.log`.

PASS: real Chrome dashboard sign-in as admin reached `/dashboard/overview` with healthy status and version 1.2.1.

PASS: AWS CLI through `http://127.0.0.1:1715` created `rr7-clean-bucket`, listed it, deleted it, and listed an empty final result.

FAIL / BLOCKED: unauthenticated requests to both documented issue intake URLs return HTTP 404. The required `beta_feedback.yml` and `compatibility_report.yml` forms are present locally but are not published on the remote default branch. No external participant was enrolled and cohort activation remains off.
