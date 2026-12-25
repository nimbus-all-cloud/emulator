# MiroFish run

Status: NOT-RUN
Timestamp: 2026-12-16T19:04:24Z
Source: https://github.com/666ghj/MiroFish
Version/commit: 7657031ac01184afe2cb220f5ee3545573b5e843 (upstream main inspected 2026-12-16)
Instance: none (no managed container `orunassa-mirofish`, no process on loopback 3000/5001)
Model/configuration: unknown — not executed
Seed: docs/validation/mirofish-seed.md
Brief: docs/validation/mirofish-brief.md
Raw report: none (run not executed)
Privacy/retention: No seed, brief, or project material was transmitted to any external service. Files are local to the repository.
Limitations: No MiroFish simulation output exists. VALIDATION.md contains an evidence-only preliminary assessment and must not be cited as simulated output. MiroFish output would be hypothesis generation, not market proof.
Reason: Required MiroFish credentials were not available in the process environment (`LLM_API_KEY`, `LLM_BASE_URL`, `LLM_MODEL_NAME`, `ZEP_API_KEY` unset; no protected MiroFish env file found). Docker 27.5.1 is available, but MiroFish requires those credentials and per policy no LLM/Zep accounts may be created and no credentials acquired or invented.

## Checks performed

- `python3 scripts/mirofish_setup.py status --target docker` → managed container not found.
- `curl http://127.0.0.1:5001/health` and `http://127.0.0.1:3000/` → no listener.
- `docker ps` → no MiroFish container; Docker host reachable.
- Environment variable names checked without printing values → no `LLM_*`/`ZEP_*`/`MIROFISH_URL` values.

## Exact setup instructions to complete the run

1. Obtain your own MiroFish credentials (LLM OpenAI-compatible endpoint key/base
   URL/model, and a Zep Cloud API key) outside this repository. An
   `OPENAI_API_KEY` is present in the shell environment, but Zep is still
   required and the key was not used without a MiroFish env file.
2. Create a protected env file:
   ```bash
   install -m 600 /dev/null ~/.config/mirofish.env
   # edit ~/.config/mirofish.env with:
   # LLM_API_KEY=...
   # LLM_BASE_URL=...
   # LLM_MODEL_NAME=...
   # ZEP_API_KEY=...
   ```
3. From the skill root (`/Users/rodrigocarvalho/.opencode/skills/orunassa-agent-swarm`):
   ```bash
   python3 scripts/mirofish_setup.py setup --target docker --env-file ~/.config/mirofish.env
   ```
4. Open `http://127.0.0.1:3000` (UI) or use `http://127.0.0.1:5001` (API;
   `GET /health`). Upload `docs/validation/mirofish-seed.md`, submit the
   prediction request from `docs/validation/mirofish-brief.md`, run the baseline
   and 2–4 scenarios with a small round count first, and download the raw
   report.
5. Save the raw report under `docs/validation/` (for example
   `docs/validation/mirofish-raw-report.md`), update this file to
   `Status: COMPLETED` with actual values, normalize findings in
   `VALIDATION.md`, and update `IDEA-DECISIONS.md` before opening the gate.
