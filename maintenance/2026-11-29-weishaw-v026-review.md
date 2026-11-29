# Original-author v0.2.26 adaptation

Reviewed original-author release: `9494105c7e350937a61bd78b3f913a5a10867f58`.
Tag object: `bb3690b32171c0f6003b55e00ddb66a8026bbcdb`.
Observed main: `f53641e53c8da5efd959595c1eac696bdc0a3a57`.
The release range contains 152 commits and 201 changed paths. Later main commits
are observed only. Ranxi is retained solely as historical provenance.

PR heads reviewed for this integration:

| PR | Exact source head | Integration review |
| --- | --- | --- |
| #12 | `0e56f9c71f7872fb81d74460d09d623aab5a7296` | Current user/group access checked when saving, evaluating and delivering. Recipient comes from the user account. PostgreSQL coordinates the event outbox. New schema is deliberately ineligible for automatic rolling upgrade. |
| #10 | `99d29b6206449f00a73d320fcb6c13980df1faf6` | Strict callback fields and signatures, independent signed query, immutable order snapshot, exact amounts, conditional status changes and existing fulfillment lease/redeem deduplication. Oversized webhook truncation fixed during integration. |
| #13 | `932627db046c28159cd0776584049f1574fd20f6` | Complete-event lookahead replays ambiguous input and transport errors. Explicit scope uses authenticated API-key ownership and suppresses fallback for other users or invalid settings. Adds focused race coverage without dependency, schema or updater changes. |
| #6 | `62a8b4903412aa96810a6f9c94261fd13f704199` | Original source labels are not authenticated host provenance. Adaptation explicitly labels the content as client supplied and not human approval; ordinary API user-message authority and separate saved-response ownership checks still apply. |

## Adaptation decisions

The upstream net patch is applied to the existing distribution rather than
replacing the entire tree. Conflicts were resolved around actual SUB6 behavior:

- Stream tool-name restoration preserves prompt/tool identity across fragmented
  events. The raw Anthropic path still cancels upstream work on downstream
  disconnect and records only already observed usage; upstream background
  draining is not introduced through the conflict resolution.
- Compact SSE heartbeat bytes use request-scoped accounting across retries and
  header waits. A stopped instance does not transfer the same bytes into a second
  counter. Real model output still prevents failover.
- Chat stream length truncation ends with `response.incomplete`; reasoning-only
  failures retain SUB6's existing terminal failure. Missing tool indexes preserve
  independent call IDs, including interleaved repeated IDs.
- Existing Mistral/Qwen capabilities, lifetime account statistics and global
  response-model visibility are retained alongside the new upstream options.
  User usage queries remain scoped to their authenticated owner.
- SUB6's tested mobile/touch/resize tooltip placement is retained. Upstream
  tooltip tests that assume a different layout are not substituted for it.
- The new Anthropic object-form tool arguments are accepted, while arrays,
  booleans and numbers remain invalid. Assistant-message coalescing preserves
  non-text parts rather than reducing them to text.
- Lazy moderation workers wait for initial queue allocation and wake on demand.
  Raw Anthropic stream errors flush held tool-name text; downstream write failure
  immediately ends forwarding while preserving already observed usage. Negative
  message-start output counts are ignored.
- Sticky-session writeback uses atomic Redis comparison. A different binding
  installed by another request survives. The existing policy for an already-bound
  account is retained, with handler-level failover and concurrent-rebind fixtures.
- No new third-party dependencies or upstream installer/workflow are imported.
  The existing CI remains read-only and runs signed-payment qualification in a
  disposable loopback PostgreSQL database.

## Explicit exclusions and older follow-up

Upstream's checksum-enforcement revert is excluded: SUB6 continues to require
release checksums. Thirteen prompt/catalog assets in `internal/pkg/openai` remain
unchanged pending separate prompt provenance/capability review. Upstream MCP
OAuth UI changes are excluded because this baseline lacks that feature. Missing
path tests are adapted to existing implementations where applicable; an upstream
test name is not evidence that an absent baseline feature has been imported.
The upstream VERSION file and upstream packaging are not distribution inputs.
The optional transport-cooldown-disable setting and tests for absent adapter APIs
are not imported; applicable transport cooldown changes use the current APIs.

Earlier safety, request-body, OAuth, Exa, usage and protocol fixes were already
adapted in v0.1.15 through v0.1.19; consult their review notes. Two older performance
changes remain deliberately deferred: `2101f4f94` batch settlement omits SUB6's
platform quota/reservation write set, and `9c3280098` group cache-miss coalescing
conflicts with reader-role and bucket-write fencing. Their unadapted upstream
implementations must not replace the existing accounting or authorization paths.
Seven-day diagnostic alignment, OIDC defaults and temporary pricing expiration
remain separate follow-up work. Rolled-back image orchestration and automatic
lossy/readable-history recovery are not enabled.

This is a selective adaptation, not a claim that every original-author feature,
commit or later main change has been merged. Final CI/build and asset receipts
identify the accepted exact source; the review itself does not prove absence of
malicious code or establish production deployment.
