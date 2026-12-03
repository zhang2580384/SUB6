# Original-author v0.2.27 integration review

## Exact sources and scope

- Public SUB6 main and formal release `v0.1.22`: `8235481d7dc1c01bf723e3613ddc35acf15a5416`.
- Original-author release `v0.2.27`: annotated tag object `bf6ede462a9d8c4a499a45df7340625b80571756`, commit `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`, tree `b9d550738f6deda05c8cf08603e71eecf506646d`; published `2026-12-02T08:35:24Z`.
- Wei-Shaw `main` observed at `667902572f6d8a064dd29cbdd05609acc549f7d6`. Commits after the release tag are not included.
- Reviewed upstream range: `9494105c7e350937a61bd78b3f913a5a10867f58..4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`, 86 commits and 179 paths. The local SUB6 candidate is based on the exact public `v0.1.22` commit and selectively adapts the runtime changes; it is not a wholesale tree replacement.

## Security and compatibility review

The review focused on request routing, authentication, moderation, billing, credential handling, outbound requests, update paths, dependencies, migrations, executable code and CI. Runtime changes and added test code were manually inspected on a risk-focused basis; this is not a line-by-line audit and does not prove that the source is free of malicious code.

- The account-exclusion setting is saved through the authenticated `/admin/risk-control` routes. Exemption is applied only when the selected upstream account ID is in the configured set. When exclusions exist, moderation for in-scope requests is deferred until after account selection. A non-excluded account is still checked; a listed account skips content moderation. If a non-excluded account is blocked after selection, consumed RPM, reserved quota and concurrency effects are not all rolled back. Treat the exemption list as a deliberate moderation-policy exception.
- OpenAI upstream connection reset before client output is retried once on the same account. If the upstream accepted the first request before the reset, it may charge twice.
- Gemini 4 Argon and Carbon input, output and cache-read prices double from `$2/$10/$0.10` to `$4/$20/$0.20` per million tokens; the existing 1.8x Priority multiplier remains. This changes subsequent usage charges and needs an explicit pricing decision before production use.
- `Retry-After` is added for rate-limit and pool-cooldown responses, bounded by `gateway.retry_after_max_seconds` (default 300 seconds). The Responses-to-Anthropic thinking fix may raise `max_tokens` to `budget+1000` when `max_output_tokens` is omitted.
- The `GATEWAY_ANTIGRAVITY_FORWARD_BASE_URL` environment variable name is misleading: the implementation accepts a mode selector and chooses only built-in Antigravity endpoints. `daily`/`sandbox` selects daily; an empty value follows the account tier; another non-empty value selects production. It does not accept an arbitrary host. The example comment is clarified accordingly.
- Both Codex setup surfaces now emit the current `[sandbox_workspace_write] network_access = true` setting and omit removed root options. This intentionally enables outbound network access inside the workspace-write sandbox, matching upstream v0.2.27; it expands the generated client's sandbox capability and must be reviewed before distribution.
- No payment-callback, signature/replay, order-ownership, recharge-crediting or payment-balance mutation code changed in the integrated range. Billing changes are limited to model pricing and existing accounting paths.
- The admin web-search test endpoint now returns provider failure details. During the final security pass, Tavily's status-body error path was found to echo the configured API key if the provider repeated it, and its default HTTP client could follow a redirect. The candidate now redacts that exact key and refuses redirects, with focused regressions added and subsequently executed using the verified portable Go toolchain.
- No SQL migration is added. The distribution migration fingerprint remains `d68e6f9d1eaeeff632726299d311995bf2b060b282f1039a25833e10e6036443`; the empty online migration plan and `rolling_compatible=false` remain.
- The upstream Go module change from `golang.org/x/image v0.41.0` to `v0.45.0` is already present in the SUB6 base, so no module change is needed. The upstream release workflow and release-tool changes are excluded. No new package dependency, installer hook or plugin is imported. No new updater permission or migration is added.
- SUB6 branding, attribution and license files remain. The rolled-back image orchestration stays disabled.

## Initial validation history

- Focused Go tests passed for account-exclusion moderation, `Retry-After`, connection-reset retry, Codex model ETag, safety-review detail redaction, OpenAI Chat Session ID behavior and related request normalization. The new admin exclusion test passed with the `unit` build tag. The pinned Mistral accumulation test passed when run with the local Python 3 shim.
- `go build -mod=readonly -tags embed -trimpath ./cmd/server` passed before version metadata was advanced; rebuild the final `0.1.23` tree before any publication.
- Nine changed frontend test files passed (316 tests). Frontend lint, i18n check, type check and production Vite build passed. The workspace supplied pnpm 11.25.0 while `package.json` declares pnpm 9.15.9; pnpm 11 rewrote the lockfile and ignored the package-level overrides. That generated lockfile diff was reverted. Re-run frontend qualification with the pinned package-manager version in CI before publication.
- A full `go test -tags unit ./...` run did not pass on this Windows host. The run hit Go runtime memory allocation failures during parallel package builds, Unix file-mode assertions, denied temporary-directory sync operations, and environment-dependent kernel/subprocess tests. It also exposed an over-broad new test assertion for existing OpenAI identity headers; that test was narrowed to the actual session-header contract and now passes independently. The full suite still needs a clean supported Linux CI run.
- The final Tavily redaction/redirect regressions were added after the prior focused run. They could not be executed in the current shell because `go.exe`/`gofmt.exe` are not installed or on `PATH`, and WSL is not installed. The prior package log shows the web-search package passed before these two tests were added; it is not evidence for the new tests.
- `git diff --check` and source-tree review must be repeated on the final commit. No formal SUB6 Release or production change is part of this review.

## Decision

The v0.2.27 runtime adaptation is integrated as the `0.1.23` source candidate. The requested upstream behavior is retained after source review: Gemini default pricing changes, explicitly configured moderation exemptions, and workspace-write networking in newly generated Codex configurations. This source decision does not configure exemptions, alter operator price cards, rewrite an existing client configuration, or authorize production deployment. A formal release requires successful full supported CI and asset qualification for the final exact commit. An audited candidate branch may be pushed to run the existing isolated Linux CI. This work did not connect to or modify production, DNS, a database or balances.

## 2026-12-03 continuation verification

- Rechecked the official v0.2.27 tag and Wei-Shaw main: release commit 4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5 (tag object bf6ede462a9d8c4a499a45df7340625b80571756); main is 667902572f6d8a064dd29cbdd05609acc549f7d6.
- The initial continuation checkpoint was ed218605a6078abe259120094e2cf88556a13b6c; the later Linux CI findings and repairs below supersede that checkpoint.
- The previously missing fresh checks now pass: go test ./internal/pkg/websearch -count=1, go test -tags unit ./internal/handler/admin -run '^TestTestWebSearchEmulationReturnsFailureCause$' -count=1, and go build -mod=readonly -tags embed -trimpath ./cmd/server (build output SHA256 E5BAD9B653EA0949B3EA811796A52BB145C315ABAF0BD79225E6F1763F3EFBC9).
- Complete supported Linux validation runs on the existing GitHub-hosted jobs. The earlier Windows full-suite failures are not evidence of a clean full run.
- At this checkpoint the candidate was locally integrated, unpublished and undeployed. The source review decision above retains the requested behavior; Linux CI, current-tree/reachable-history privacy review and final artifact qualification are the remaining publication checks. The repository's existing GitHub-hosted Linux jobs can run these checks without Docker or WSL on the preparation host.
- Wei-Shaw main has a separate post-release merge, PR #9162 (667902572f6d8a064dd29cbdd05609acc549f7d6), adding default-off Simple-mode API-key group isolation. It is absent from this candidate and remains a separate review item.

## 2026-12-03 full-suite integration repairs

Candidate `85bf93467feccb78131f4c48e2a0bfd2c1d98b36` failed the backend unit-test job in Linux CI `47008387557`. Its distribution, quota integration and sidecar jobs passed, but that run did not qualify the candidate for main or release. The failure and first-attempt artifacts were retained separately.

- The new connection-reset retry could replay an already-authorized HTTP 400 history replacement. Both streaming and non-streaming handler tests correctly rejected the extra send. Reset retry now respects the existing native-history/tool-result no-replay policy and controlled-experiment boundary. A new service regression covers reset before headers and before SSE output after the authorized replacement. Original handler request-count, route and owner-record assertions remain unchanged.
- Legacy bridge history exhaustion was incorrectly applied after an ordinary bounded-history turn to client-supplied native opaque history. Such turns now use the existing native representation, with authoritative account admission, owner records, source/final-wire validation and unsent-turn recovery still checked before dispatch. This does not increase the legacy per-connection/process history budget. The original `bridge_inherited_model` regression must still observe the replacement account, inherited model and unchanged ownership evidence.
- The repeated-midnight fixture selected Cuba's 2026 fall-back, which tzdata 2026f canceled. It now uses the historical 2024-11-03 fold, retains the 25-hour/25-bucket assertions and additionally checks the exclusive end's offset. Production calendar logic is unchanged.
- Local focused regression now covers 371 leaf cases (409 test nodes) across five packages, without skips. An initially broader Windows run retained two unrelated filesystem-mode/directory-sync failures; those cases remain mandatory in the complete supported Linux suite.

These repairs require a new exact-commit full Linux run, source/reachable-history review and fresh distribution artifacts. The matching formal Release and `build-info.json` establish final publication status; this review never establishes a production deployment.
