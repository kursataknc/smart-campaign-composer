# ADR-0013: A notice, not a block, when a draft repeats text that was already sent

Status: accepted (2026-12-06)

## Context
The case says the same person never gets the same message twice. The system guarantees it inside one campaign and channel (`UNIQUE(campaign_id, user_id, channel)`, one idempotency key per message). Two *different* campaigns are a separate matter: a marketer who approves the same brief twice sends the same person the same SMS twice, and README listed that as a known limit ("Nothing stops two campaigns..."). The original plan's default #3 had decided against a cross-campaign content-hash dedupe; this ADR keeps that and makes the situation visible instead.

## Decision
- **D1 Warn at the review step, never block.** `GET /campaigns/{id}/repeats?revision=N` returns `{revision, sms, email, total}`: how many people in the draft's audience already have, from another campaign, exactly the text they would receive now. The review step shows "N people already got or will get this exact text ... Nothing is blocked". The notice takes no part in `canApprove`; a failed read shows nothing, and the server never consults it at approval.
- **D2 Compare what the person would receive.** The draft is rendered for each recipient the way approval renders it (`first_name` filled in, over-limit recipients left out), and compared on `(user, channel, rendered_body)` plus `rendered_subject` for email against existing `messages`. A different name or a different word is not a repeat; a recipient who would be skipped is not counted.
- **D3 Which rows count.** `queued` and `sending` rows count whatever the campaign's age, because a scheduled campaign (ADR-0012) approved days ago may still be waiting. `sent` rows count when `sent_at` is within 24 hours (`campaign.RepeatWindow`, read from the injected clock). `failed` rows count only when an attempt may have been delivered (`queue.AmbiguousOutcomesSQL`, the same list ADR-0011 uses), within the same window. `skipped` rows never count, which also leaves out a cancelled campaign (its rows are skipped, ADR-0012 D6).
- **D4 Counts only, for one revision.** The response holds four integers and no contact data (ADR-0011). The request names the content revision and a revision other than the latest is `409 content_changed`, so the page never shows a notice for text that has since been edited. A campaign that is not a draft is `409 invalid_state`. The browser drops the notice when the revision changes and ignores a slow answer for an older one.
- **D5 A separate read, not a field of the campaign.** The campaign is polled; this read renders the whole audience and looks every recipient up in `messages`, so it runs once per revision, from the review step only. It needs an index on `messages (user_id, channel)` (migration `0009`).

## Alternatives rejected
- **Block the approval when a repeat exists.** A marketer may repeat on purpose (a reminder, a second wave), and the sender cannot know. A block needs an override, which is a warning with extra steps.
- **A cross-campaign dedupe by content hash at send time** (silently skip a person who already has that text). It changes what "approved" means: the human approved N recipients and fewer would be sent. It also needs a policy for the window and for failed rows. Rejected in the original plan and again here.
- **Compare templates, not rendered text.** Cheaper (no per-recipient render), but it counts people who got a different greeting and misses nothing the render comparison would not; and it cannot tell that a recipient was skipped for length. Rendered text is what the case's sentence is about.
- **Key the window on `campaigns.approved_at`.** A campaign approved three days ago can still send tomorrow (Phase 13), so its people would be missed.

## Known limits
- The comparison is exact text. A copy that differs by one word is a different message, and the notice stays silent.
- The window (24 hours) is a constant. A person who got the text last week is not reported.
- The read renders every recipient and looks each one up in `messages`. The first version had no index that led with the user (the unique index leads with `campaign_id`), and at 200,000 message rows (40 campaigns of 5,000 people, a 192-person audience) the read took about 1.5 s against 12 ms with 428 rows. Migration `0009` adds `messages_user_channel_idx (user_id, channel)`; the same read then took about 12 ms, and `TestRepeats_LookupUsesTheUserChannelIndex` keeps the access path. Not measured: millions of rows, an audience of tens of thousands, or the cost of the extra index on the queue's inserts.
- Nothing prevents a second approval after the warning; that is the point of D1.

Plan: no separate plan file; the design points were settled in the planning session before the first test.
