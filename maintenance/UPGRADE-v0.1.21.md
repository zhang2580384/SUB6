# SUB6 0.1.21 qualification and upgrade notes

This candidate combines SUB6 PRs #12, #10, #6 and #13 with selected original-author
Wei-Shaw/Sub2API v0.2.26 fixes. The public base is v0.1.19 at
`6b96c6e03df0692de41c6ca139c43ddfc278e290`. Release availability is established
by a matching formal tag, build-info and verified assets, not this source note.

The existing v0.1.20 tag is preserved at
`4a20bf05546c15dd0bf290407f7c01a6e00865e6`. It did not receive a formal Release
or installation assets before PR #13 was added. This version includes that
entire source plus the reviewed DeepSeek correction.

## Features and fixes

- DeepSeek Chat Completions first-event repair checks the complete event delimiter
  before removing the known malformed placeholder. Optional account/user scope
  uses authenticated API-key ownership, preserves explicit disable/invalid settings,
  and retains real chunk IDs, usage, EOF and transport errors. Only supported
  Flash/Pro API-key routes use the broader opt-in behavior; no production setting
  is enabled by publication. See `deepseek-chat-sse.md`.
- Group monitor cards offer email subscriptions with owner/group authorization,
  persistent event deduplication and retryable delivery. Existing users remain
  unsubscribed. SMTP delivery is at least once; see
  `2026-11-29-monitor-email-subscriptions.md` for sampling and incident rules.
- Optional Qufu payment supports automatic splitting and configurable IPv6
  compatibility. Signed callbacks require independently signed query confirmation,
  the saved merchant/channel/currency policy, exact minor-unit amounts and order
  ownership. Expired orders have a bounded recovery window; cancelled orders do
  not recover automatically. Refunds are not supported by this adapter.
- Current client-supplied Codex handoff/automation events can form an HTTP
  Responses turn. Their text explicitly identifies the client-supplied origin
  and states that the event is not human approval. This does not authenticate a
  desktop host or weaken response ownership, tool IDs or request validation.
- Original-author fixes include split tool-name restoration, incomplete stream
  terminal events, parallel index-less tool calls, Gemini tool thought signatures,
  compact heartbeat accounting across retries, upstream reachability cooldowns,
  Kimi 3.1 compatibility, moderation queue/image handling, account statistics,
  optional channel response-model visibility and proxy selection diagnostics.
- Integration corrections retain assistant media when coalescing messages,
  associate interleaved tool fragments with their original call ID, reject
  unsupported scalar/array tool arguments and reject oversized webhook bodies
  before provider lookup. SUB6 cancellation and observed-usage accounting remain.

## Migration boundary

Migration `345_monitor_email_subscriptions.sql` adds three isolated tables.
The exact fingerprint is
`ccc90bf7be20f89e36b597bd1c6fe46a6d1a3531388b77eea4a9a1cb7a79f8f9`.
The package declares `rolling_compatible=false` and no online migration plan.
The existing controller must reject automatic adoption with
`migration_review_required`; no controller plan or fingerprint bypass is added.
An installation with private migrations needs its own compatibility review.
Preserve the database, pending outbox and transactions on application rollback.

Source publication is separate from deployment. This maintenance change does
not connect to or change any production service or database. A later rollout
needs explicit authorization and a reviewed schema plan. Preserve active
WebSockets; a single full-service switch can briefly reconnect clients or return
502. The independent updater sidecar has its own version and acceptance.

## Review scope

The original-author range is v0.2.25
`348997267d756eab5729bb6b78a275a15d18796a` through v0.2.26
`9494105c7e350937a61bd78b3f913a5a10867f58` (152 commits, 201 net paths).
See `2026-11-29-weishaw-v026-review.md` for selective adaptation and exclusions.
LGPL-3.0, upstream attribution, SUB6 branding, billing delivery/deduplication,
usage retention and the default-disabled recovery policies are retained.

Final qualification requires all source, distribution, PostgreSQL integration
and sidecar jobs on the exact published commit. Payment acceptance uses signed
loopback gateway responses and real disposable PostgreSQL transactions, including
concurrent callbacks, rejected identities/amounts, rollback/retry and foreign
redeem ownership. It is not a live merchant settlement certification. Source,
reachable history and release assets require independent privacy review; scans
alone do not prove that code is free from malicious behavior.
