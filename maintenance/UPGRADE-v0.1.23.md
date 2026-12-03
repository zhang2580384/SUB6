# SUB6 0.1.23 upgrade notes

This candidate is based on formal SUB6 `v0.1.22`, commit
`8235481d7dc1c01bf723e3613ddc35acf15a5416`, and selectively adapts the
original-author `v0.2.27` release at `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`.
The upstream release tag object is `bf6ede462a9d8c4a499a45df7340625b80571756`.
Wei-Shaw `main` was observed at `667902572f6d8a064dd29cbdd05609acc549f7d6`;
later commits are not included. This document describes the qualified source's
scope and upgrade constraints. Use the matching GitHub Release and
its exact `build-info.json` for publication status.

## Changes and operational effects

- Risk control can exempt configured upstream account IDs from content moderation.
  For in-scope requests, moderation moves to after account selection when an
  exclusion list is configured. Non-excluded accounts are still audited. A
  selected excluded account bypasses that audit. Blocked requests may already
  have consumed RPM, reserved quota or concurrency capacity; those side effects
  are not all rolled back.
- Rate-limit and pool-cooldown replies include `Retry-After`; the maximum is
  configured by `gateway.retry_after_max_seconds`, defaulting to 300 seconds.
- Compose exposes `GATEWAY_ANTIGRAVITY_FORWARD_BASE_URL` as a mode selector,
  despite its name: empty follows account tier, `daily`/`sandbox` selects the
  built-in daily endpoint, and any other non-empty value selects the built-in
  production endpoint. It does not accept an arbitrary host.
- An OpenAI upstream reset before client output triggers one same-account retry.
  A request accepted upstream before the reset may be billed twice. Existing
  native-history/tool-result no-replay boundaries take precedence, including an
  already-used HTTP 400 history-recovery attempt.
- Generated Codex configurations use `[sandbox_workspace_write]` with
  `network_access = true`, allowing outbound network access from the
  workspace-write sandbox. This follows the upstream v0.2.27 default and expands
  client sandbox capability; review the policy before distributing the config.
- Gemini 4 Argon and Carbon input, output and cache-read rates double to
  `$4/$20/$0.20` per million tokens. Priority rates retain the 1.8x multiplier.
  Review account/group pricing and customer notices before any production use.
- Other included fixes cover Responses-to-Anthropic thinking budgets, Codex hidden
  model handling and ETags, WebSocket history bounds, error-detail redaction,
  request replay safeguards and transport compatibility. See the review record
  for scope, exclusions and test evidence.

## Schema, configuration and rollback

No database migration is added, and the migration fingerprint is unchanged from
0.1.22. The candidate keeps the empty online migration plan and
`rolling_compatible=false`; no controller transition is approved by this source
merge. New optional retry-after configuration defaults to 300 seconds. Before
application rollback, check whether the old binary accepts that key and remove it
if its configuration validation rejects unknown fields. No database restore is
required for this code change; retain existing records and balances.

Pricing is embedded application data, so changing binaries changes future
calculation rates. The same-account retry can duplicate upstream charges. The
account exclusion is a moderation-policy change and requires deliberate review.
Preserve SUB6's existing billing deduplication, usage retention and WebSocket
behavior. The previously rolled-back image orchestration remains disabled.

## Qualification status

Focused regressions, the embedded backend build, changed frontend tests, lint,
i18n, type checking and frontend build passed. The quick-config regression after
the v0.2.27 template alignment passed (18 tests; 9 skipped). The full tagged Go suite did not
pass on the Windows preparation host due memory/resource pressure and
platform-dependent filesystem, kernel and subprocess failures. A full clean Linux
CI run on the final exact commit is required before publication. The local
candidate has not been published, packaged as a formal release or deployed.

See `2026-12-02-weishaw-v027-review.md` for exact review findings and validation
details. The requested pricing, moderation-exemption and generated sandbox
network-policy changes are retained after source review. Formal publication
requires a supported Linux test run and final source/history/asset qualification.
Production adoption and its operational settings remain separate decisions.

## 2026-12-03 verification update

The first full Linux run exposed two integration regressions in reset-retry and native WS history handling, plus an obsolete DST fixture. These are repaired with the original request-count, ownership and replacement-account assertions retained. Local focused regression covers 371 leaf cases without skips; complete Linux qualification and fresh artifacts are required for the final exact commit. Read the matching Release for final CI and asset verification. See `2026-12-02-weishaw-v027-review.md` for the retained failure evidence and separate post-release upstream change. Publication does not establish production deployment or schema compatibility.
