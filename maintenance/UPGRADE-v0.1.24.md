# SUB6 0.1.24 upgrade notes

This release follows v0.1.23 (`0ce355c99c253566f86a3abaa34855cb55ff7405`) and integrates SUB6 main `9be25cc566dcb70c4357919e360c445668a8e7eb` with the [reviewed source changes](2026-12-12-weishaw-v028-v029-review.md) at `f3d488e49c0298c5d7a27db04a7c1f9b46b84805`. It selectively adapts Wei-Shaw Sub2API v0.2.28 at `aa5d53fe81509314f371d53e3b3aa6495ac88b00` and v0.2.29 at `b0d97176144fddc6e860a011bb43e10397650165`. The review covers 262 upstream commits and 512 changed paths. It is a risk-focused review and is not a guarantee that the source is defect-free or malicious-code-free.

## Included changes

- DeepSeek native Search, Fetch, TTS, ASR and OCR endpoints with usage billing from PR #15. Check pricing before enabling paid traffic.
- The administrator version panel and binary banner report the Wei-Shaw source snapshot. The retained plugin host API stays at 2.21.3.
- GPT-6.3 Astra model metadata, snapshots, modalities, pricing, reasoning ceilings and persistent-mode handling.
- Composite cross-platform account pools, Ollama Cloud legacy and credits modes, model pricing gates and channel monitoring.
- Codex zstd request compression, selected upstream JSON gzip compression, large-body zero-copy handling and WebSocket queue/bridge fixes.
- Gemini `/v1/responses`, grounding/search event conversion, ownership-bound continuation state and document/tool compatibility.
- GPT Image 2.6 direct image, mask and markup input handling with moderation and 404/405 edit fallback.
- Simple-mode group isolation, custom relay Fast/Ultrafast controls, reset-credit 5h/7d windows and CC Switch transport selection.
- Model-level cooldown fixes, payment expiry-query retry, verified late-payment recovery and duplicate settlement protection.

## Configuration changes

The following remain disabled or empty by default.

- `simple_mode.group_isolation` / `SIMPLE_MODE_GROUP_ISOLATION`
- `gateway.upstream_gzip_request_hosts` / `GATEWAY_UPSTREAM_GZIP_REQUEST_HOSTS`
- Codex zstd request compression
- Custom relay default-tier override
- Codex image-generation bridge

Automatic reset-credit selection defaults to both 5h and 7d windows. Anthropic API-key Chat Completions use ephemeral prompt caching by default. Pass `cache_control: false` or `null` to opt out. Invalid and conflicting custom API keys now both return `400 API_KEY_UNAVAILABLE`. Invalid or missing WebSocket continuation state can produce an explicit error or close code 1008. A sent recovery request whose delivery cannot be confirmed returns SUB6's 409 safety error and must not be retried across accounts.

## Database migration

Migration `347_ollama_cloud_channel_monitor_provider.sql` adds `ollama_cloud` to the validated provider checks for `channel_monitors` and `channel_monitor_request_templates`. Existing provider values and rows are retained. The migration changes the fingerprint from `d68e6f9d1eaeeff632726299d311995bf2b060b282f1039a25833e10e6036443` to `514681e3f484003966ff23c9e8acc0ac2b1c82b10a3d80c2fe13583d9c72e84f`.

The managed updater keeps `rolling_compatible=false` and requires a separately reviewed migration plan. Schedule a maintenance window, back up the database and configuration, and measure the constraint lock and validation time on a representative copy. The old binary may not understand Ollama-dependent rows or settings. Do not force rollback to an older application against the expanded schema. Drain active HTTP/SSE and WebSocket traffic. Before application rollback, disable new Ollama writes, reconcile incompatible records and settings, and verify the previous binary on the expanded schema. Preserve the expanded schema and all transactions. Never restore an older database over live balances or payments.

## Validation

The release candidate passed frontend tests, lint, type checks, production build, Go module verification, backend package tests, migration fresh/upgrade tests, embedded Linux build and isolated Linux startup smoke. Linux CI, race jobs and real Redis integration remain required release gates and are run by GitHub Actions for this commit. No production service, database, DNS, firewall or balance was changed by this release.
