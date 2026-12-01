# SUB6 0.1.22 qualification and upgrade notes

This release candidate packages reviewed PR #14 on public main
`c289c6f998be2f36fd2d279a56ec34eed96a58ff`, following formal 0.1.21
`b8660d9eefc988479d3e500c62627d51e4a46bd8`. Its PR head is
`47a45d61ab6a042586e2bf809cfd2fa4ab980810`. The matching formal release,
build-info and verified assets establish availability; this document alone does not.

## Email improvements

- Price-change subscription emails include the group name and observed old/new
  group rates. Where a subscriber has a personal override, the email also shows
  that account's effective rate. Other users' overrides are not included.
- Every queued event stores an immutable rate snapshot in the same transaction
  as the subscription state. Later edits and SMTP retries preserve earlier values.
- The current-site link uses the configured frontend URL with `/monitor`, retaining
  a path prefix. Only HTTP(S) URLs without embedded credentials are accepted;
  query strings and fragments are removed, and names and links are HTML escaped.
  Missing or invalid configuration produces a plain instruction to sign in.
- Existing access checks and the account's current email address remain in use.
  Legacy events send the generic notice; an absent old baseline is labelled as
  unrecorded. Polling remains once per minute and SMTP delivery is at least once.
  Changes that occur and revert between polls may not be observed.

See `2026-11-30-monitor-price-change-details.md` for implementation and test scope.
All 0.1.21 functionality and its upstream exclusions are retained. No new upstream
commits, dependencies, installer behavior or controller permissions are introduced
by this version preparation. Original-author v0.2.26 remains at
`9494105c7e350937a61bd78b3f913a5a10867f58`; its later main VERSION synchronization
is observed separately, not counted as a newly integrated fix.

## Migration and rollback

Migration `346_monitor_price_change_details.sql` adds a nullable JSONB
`price_change` column to the existing monitor outbox. It uses a five-second lock
timeout and does not rewrite existing business records. Apply migrations before
starting the new binary; a blocked DDL must be retried after the blocking transaction
finishes. Earlier public releases also need migration 345 from 0.1.21.

The fingerprint calculated from the actual SQL files is
`d68e6f9d1eaeeff632726299d311995bf2b060b282f1039a25833e10e6036443`.
The package retains `rolling_compatible=false` and an empty online migration plan.
Existing controllers must reject automatic adoption with `migration_review_required`.
Do not change the fingerprint or bypass the controller to force an upgrade.
Private migrations and custom builds require a separate compatibility plan.

Application rollback retains the new column, pending notifications, expanded
schema and all transactions. Old binaries send generic price emails and may drop
the new baseline fields on state updates; re-upgrade may need a new baseline.
Never restore an old whole database to roll back the application. Preserve active
WebSockets during a later authorized rollout; a single full-service switch can
briefly reconnect clients or return 502. The independent sidecar requires its
own qualification.

## Qualification and deployment boundary

Release qualification requires the final version commit's full source,
distribution, PostgreSQL integration and sidecar checks, including email race,
snapshot, retry, authorization and rollback tests. Verify current source and all
reachable publication history, then inspect all six release assets, source blobs,
image layers, embedded binary version and whole-file download hashes. Existing
tags and assets are not replaced. Static review and scanners do not prove absence
of malicious code.

Source and asset publication does not deploy any installation. No production
connection or change is part of this release preparation. Preserve SUB6 branding,
LGPL-3.0 and third-party attribution, billing deduplication, usage retention and
the default-disabled image orchestration and experimental recovery policies.
