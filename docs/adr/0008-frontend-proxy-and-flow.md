# ADR-0008: Frontend, same-origin proxy, flow state machine and live panel

Status: accepted (2026-12-02)

## Context
Phase 7 adds the Vue 3 UI: brief, audience, streamed content, edit and approve, live delivery. The backend contract is fixed (ADR-0006, ADR-0007) and must not change for the UI's sake. Plan: `docs/superpowers/plans/2026-12-02-phase-7-frontend.md`. Hard rules that reach the browser: no LLM text is ever interpreted (no `v-html`), no silent truncation, no secrets in the frontend, one person never gets a message twice (the UI approves a stored revision only).

## Decision
- **D1 One origin through nginx, not CORS.** The `frontend` compose service serves the built app and proxies `/api/` to `server:8080` with the prefix stripped. The browser never sees the backend port and the API needs no CORS code. `proxy_buffering off`, `gzip off`, HTTP/1.1 with `Connection ""`, `proxy_read_timeout` and `send_timeout` 3600 s keep SSE flowing. `client_max_body_size 128k` is above the backend's 64 KiB limit (`api/json.go`), so an oversized body gets the backend's JSON 413, not nginx's HTML. Rejected: CORS on the Go server (more code and a wider surface), a dev-only Vite proxy as the only story (nothing to test in production shape).
- **D2 CSP and headers** (`nginx/security-headers.conf`, included at server level and in each location that sets its own `add_header`): `default-src 'self'; connect-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`, `nosniff`, `Referrer-Policy: no-referrer`. A second wall behind "no `v-html`": a source-scan test forbids `v-html`, `innerHTML`, `outerHTML`, `insertAdjacentHTML`, `document.write`, `eval(` and `new Function`, and a component test renders hostile strings as text. `/assets/*` that does not exist is a 404 (never the app as 200), and `index.html` is `no-cache`, so a rebuild cannot leave a cached page pointing at deleted files.
- **D3 Characters are Unicode code points** (`Array.from` / `for..of`), the same as the backend's `utf8.RuneCountInString`. One fixture, `backend/testdata/runes.json`, is read by a Go test and by vitest, so the two cannot drift. Examples:

  | text | code points |
  |---|---|
  | `😀` | 1 (two UTF-16 units, `.length` would say 2) |
  | `İ` (U+0130) | 1 |
  | `ş` composed (U+015F) | 1 |
  | `ş` as `s` + U+0327 (NFD) | 2 |
  | `İ` as `I` + U+0307 (NFD) | 2 |

  We do not normalise: the server does not, and the limit is measured on what is stored.
- **D4 The counter estimates a template.** The backend measures after rendering `{{first_name}}`, with the longest first name in the audience (never below the fallback word `Müşterimiz`, 10). The browser cannot know that name, so the counter counts each `{{first_name}}` as 10, a lower bound of what the server counts. Counting it as typed (14) was shipped first and contradicted the server: a text of exactly 160 after rendering showed red while Approve stayed enabled (review finding I1). Text the counter accepts can still be refused for a longer name; the server's message is shown inline with its numbers. Backend untouched (owner decision G4); `max_first_name_runes` in the segment response is listed as a next step.
- **D5 Flow is a pure state machine** (`flow/machine.ts`: `transition(state, event)`), phases `empty, creating, loading, notfound, failed, audience, streaming, review, saving, approving, stale, approved`. `canApprove(state, {dirty})` is the single source of both the Approve button and its visible reason. Approve always sends the stored revision (`{"revision": N}`), never a draft in the editor; `409 content_changed` and `409 invalid_state` lead to a re-read, not to a retry. Every answer is tagged with an epoch: a response that arrives for a campaign the user already left (slow restore, approve, save, reload) is dropped, so it can never replace or approve the campaign on screen.
- **D6 SSE parsing is ours** (fetch + `ReadableStream` + `TextDecoder({stream:true})`, a WHATWG-style push parser that is independent of chunk boundaries and handles CR, LF and CRLF). Needed because the content stream is a POST, which `EventSource` cannot do. An event that does not parse ends the stream with the client error `bad_event` and cancels the response (so the server stops too). Raw model output is never displayed; previews are display-only and only one `final` opens edit and approve. HTML error bodies from the proxy (413, 502, 504) are mapped by status to a generic message and never read.
- **D7 Live panel uses `EventSource`** (it reconnects by itself and the endpoint is a GET). Each `status` event is a full snapshot. The client closes the source on `completed`, including when the first event is already `completed` (a refresh after the end). On an error: `readyState` connecting shows "reconnecting"; closed reconciles with `GET /campaigns/{id}` (404 shows not found, anything else shows "lost" with Retry). Retry keeps the last numbers of the same campaign. Before the first snapshot the total is `queued.sms + queued.email` (messages), because `queued.total` counts recipients. The page is restorable from `/c/:id`; the last id is remembered in `localStorage` because there is no list endpoint (G2).
- **D8 Accessibility:** one polite live region (announce store), skip link, focus moves to the heading of the step that becomes active, to the preview when streaming starts, to the SMS field when a draft is ready, and to the Generate button when a stream is cancelled; errors are `role=alert` and take focus; contrast pairs are tested against WCAG AA over the tokens (light and dark); axe runs in every screen test (colour-contrast and region rules cannot run in jsdom, so contrast is the token test plus a manual look).
- **D9 UI:** hand-written CSS tokens, no UI library, no external fonts or requests; layout A (one column of step cards). The mode badge reads `campaign.model`: `demo` shows "Demo mode (mock LLM, no API key)". TypeScript is pinned to `~5.9.3` because `vue-tsc` 3.3.14 fails with TypeScript 7.
- **D10 `allow_empty_audience` is not exposed.** An empty audience closes approval (`empty_audience`); sending nothing on purpose is an API feature, not a marketer's button.
- **D11 Playwright rejected.** A browser test runner costs a browser download, a second toolchain and slow CI for what these layers already cover: component tests per state, a real-nginx proxy test, an API end-to-end script through the proxy, and one manual pass in Chrome (screenshots and `demo.mp4` in `docs/screenshots/`).

## What the tests prove (and do not)
- 272 vitest tests, no key and no network. 12 deliberate mutations of the plan's guards, plus 11 after the review (a surviving one in the approve guard led to a stronger test), are each caught by a named test.
- `make test-proxy` builds the real image behind a fake slow SSE upstream and checks event timing, an idle stream, body limits (64 KiB passes, 300 KB gets 413), headers, the SPA fallback, 404 for missing assets, `no-cache` on the page and the read timeout. **Honest limit:** only a short `proxy_read_timeout` makes it fail. `proxy_buffering on` and `gzip on` do not delay a plain chunked stream on nginx 1.27, so those two directives stay as explicit guarantees the test does not prove (and the fake upstream does not send `X-Accel-Buffering`, as the real server does).
- `make e2e` drives the whole flow through the proxy with curl (create, stream, save, approve, idempotent re-approve, events until `completed`).

## Known limits
- **G2** no list endpoint: only the last campaign id is remembered, in this browser.
- **G4** `max_first_name_runes` is not in the API; the counter is an estimate (D4).
- **G6** a refresh during content streaming loses the stream; reopening shows the audience and Generate runs again (a new revision).
- **G7** the create call can take up to a minute (the model call); there is a Cancel, which leaves the draft the server already made.
- The `queued` figure counts recipients, the delivery table counts messages (sms + email); the approved card says so.
- nginx resolves `server` once at start: after the server container is recreated, restart the frontend. `/api/metrics` and `/api/healthz` are reachable through the front door (the port is bound to localhost; there is no authentication in this build).
- Leaving the page while a create is running keeps a draft the user never sees and changes the remembered id.
- Line breaks and tabs in SMS or subject are refused by the server (`content_invalid`) and not flagged earlier in the browser.
- The parser differs from WHATWG in two inputs the Go server never sends: an event ended by a lone CR at the very end of the stream, and a colon-less `data` line.
- The counter does not announce crossing the limit through the live region.
- `segment_missing` is a dead end with a useless Retry, and a failed Reload in `stale` turns the page into the error card.

## Updated (2026-12-03)
- The known limit "nginx resolves `server` once at start" is **fixed**: nginx re-resolves it through Docker's DNS (`resolver 127.0.0.11`, variable `proxy_pass` with a rewrite that strips `/api`). `make test-proxy` moves the upstream to a new address and checks path and query pass unchanged.

## Updated (2026-12-06)
- **D4's estimate now uses the real number, and G4 is resolved.** Every content object (stream `final`, edit, read, approve) carries `max_first_name_runes`; the counter counts `{{first_name}}` as `max(10, that)`. A missing, negative or non-integer value counts as 10. Only the number leaves the server.
- **Correction of D4's wording:** it listed the field "in the segment response". It is on the **content** instead, because approval does not query names: it re-validates with the value stored on the revision. Rejected: a live value on the segment (a number approval never uses, and two audience queries on every read); both fields (two numbers for one counter).
- **Save is never stricter than the server** (owner decision). Save and `aria-invalid` close only when a text is over its limit with the fallback length 10. A text that fits at 10 but not with the stored number is marked "may not fit the longest name"; Save stays open and the server decides, its 422 shown inline. Rejected: closing Save on the stored number (it would block text the server accepts after the longest name has left).
- **Known limit:** the number is the revision's, while an edit is checked against today's audience. If a longer name joined since, the counter does not warn (also after a reload) and Save can answer `content_over_limit`; if the longest name left, it warns although the server accepts. Approval is unchanged: it validates with the stored number and skips a recipient whose name no longer fits (`TestNameBudget_AudienceChangesAfterRevision`, `TestApprove_LongNameAfterValidation`).
- **G2 is resolved:** there is a campaign list at `/campaigns` ([ADR-0011](0011-campaign-list-and-manual-retry.md)). Home still offers the remembered campaign.
