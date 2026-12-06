# SMS Segment Counter (GSM-7/UCS-2) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (Native) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Under the SMS editor, tell the marketer which encoding the text needs and how many SMS segments it becomes. Information only.

**Architecture:** A pure browser module (`frontend/src/lib/sms.ts`) with the GSM 03.38 character tables and a packing counter, fed by the same `{{first_name}}` length Phase 10 uses. One new line in `ContentStep.vue`. No API, backend, migration or limit change.

**Tech Stack:** Vue 3 + TypeScript + vitest.

**Spec:** owner's roadmap "Faz 11": information only; the 160 code point limit stays (case wording); GSM-7 basic plus extension characters (counted as 2), 160/153; UCS-2 70/67 in UTF-16 units; tests say explicitly which encoding each Turkish letter forces; one fixture, and whether the server needs a counter is discussed here.

## Design decisions (owner approved, 2026-12-06)

**D1. `{{first_name}}`: show the range.** The browser knows only the length of the longest name (Phase 10), not its letters, and letters decide the encoding: `ş ğ ı İ ç` are outside GSM-7, as is the fallback word `Müşterimiz`, and many seeded names. So the template is counted twice: the name as `n` GSM-7 letters, and as `n` letters outside GSM-7. Equal results are shown once.
Rejected: only the worst case (a template with the variable could never read GSM-7, so the number would say nothing about the copy); only the optimistic case (understates cost); per-recipient segments computed by the server at approval (API change and storage for an informational figure).

**D2. No Go counter.** Nothing on the server uses segments, so Go code would exist only to check TypeScript. The fixture therefore lives with the frontend and its numbers are derived by hand from the character tables, not produced by the code under test.
Rejected: a Go twin reading a shared `backend/testdata` fixture as `runes.json` does (dead production code).

**D3. Greedy packing, not `ceil(units / size)`.** An extension character (ESC + code) and a surrogate pair are not split across segments, so a segment can be left one unit short. `€` x 153 is 3 segments, not 2.

**D4. Neither `Ç` nor `ç` counts as GSM-7.** Unicode's GSM0338.TXT (table 2.0) maps 0x09 to small `ç` and notes that the ETSI GSM 03.38 specification shows a capital `Ç`; we have not read the specification itself, and the sources disagree on `Ç`/`ç` at 0x09. The estimate is deliberately on the expensive side. Encoders can therefore differ in either direction. Leaving both out never understates the cost; the price is overstating it for whichever letter a given network does accept.
Rejected: `Ç` only (understates for `Ç` where an encoder follows the Unicode mapping, overstates for `ç`); `ç` only (the mirror image); both (understates on either kind of encoder for one of the two).

**D5. Not modelled:** the Turkish national language shift tables of TS 23.038 (need a header and carrier and handset support, and the mock provider has no such thing); a provider that transliterates.

## Global Constraints

- Information only: Save, Approve, `aria-invalid`, `LIMITS` and `Counter.vue` do not change; nothing truncates.
- GSM-7: 160 single, 153 per part. UCS-2: 70 single, 67 per part, in UTF-16 units. Extension characters cost 2.
- Empty text is 0 units, 0 segments, and shows no line.
- Tests need no API key or network. Each new test is seen RED first. Mutation evidence for every rule.
- Code, comments, commits and docs in English; no home directory paths in any document.
- Stage explicit paths. No push, no merge. No `make down`, no `make test-proxy`, nothing outside this worktree. The session export (`11-phase-11-sms-segments.md`) is the owner's.

## Review Focus

1. Decomposed (NFD) letters, such as `o` + U+0308: UCS-2, although composed `ö` is GSM-7 (Task 1 fixture).
2. Pasted typographic punctuation (`’ “ ” —`) or a no-break space forces UCS-2 (Task 1 fixture).
3. A mistyped or unknown variable stays as typed and its braces cost 2 each (Task 2).
4. An escape or surrogate pair on a segment boundary (Task 1 fixture).
5. Characters that look harmless: tab and the backtick are not GSM-7; LF, CR and form feed are (Task 1 fixture).

---

### Task 1: `smsSize`

**Files:**
- Create: `frontend/src/lib/sms.ts`, `frontend/src/lib/sms.test.ts`, `frontend/src/lib/sms.fixture.json`

**Interfaces:**
- Produces: `type SmsEncoding = 'GSM-7' | 'UCS-2'`; `interface SmsSize { encoding: SmsEncoding; units: number; segments: number }`; `smsSize(text: string): SmsSize`; `GSM7_BASIC: string`; `GSM7_EXTENSION: string`.

- [ ] **Step 1: Write the fixture** (`[{ "name", "text", "encoding", "units", "segments" }]`, texts written out in full, non-ASCII as `\u` escapes where invisible or ambiguous):

| name | text | encoding | units | segments |
|---|---|---|---|---|
| empty | `` | GSM-7 | 0 | 0 |
| 160 letters | `a` x160 | GSM-7 | 160 | 1 |
| 161 letters | `a` x161 | GSM-7 | 161 | 2 |
| two full parts | `a` x306 | GSM-7 | 306 | 2 |
| one past two parts | `a` x307 | GSM-7 | 307 | 3 |
| 80 euro | `€` x80 | GSM-7 | 160 | 1 |
| 81 euro | `€` x81 | GSM-7 | 162 | 2 |
| escape pair on the boundary | `€` x153 | GSM-7 | 306 | 3 |
| 160 euro | `€` x160 | GSM-7 | 320 | 3 |
| every extension character | `\f^{}\[~]\|€` | GSM-7 | 20 | 1 |
| LF and CR | `a\n\rb` | GSM-7 | 4 | 1 |
| Turkish ö Ö ü Ü (one case each) | single letter | GSM-7 | 1 | 1 |
| Turkish Ç ç ş Ş ğ Ğ ı İ (one case each) | single letter | UCS-2 | 1 | 1 |
| 70 UCS-2 | `ş` x70 | UCS-2 | 70 | 1 |
| 71 UCS-2 | `ş` x71 | UCS-2 | 71 | 2 |
| two full UCS-2 parts | `ş` x134 | UCS-2 | 134 | 2 |
| one past | `ş` x135 | UCS-2 | 135 | 3 |
| one letter turns all to UCS-2 | `a` x100 + `ş` | UCS-2 | 101 | 2 |
| surrogate pair on the boundary | `😀` x67 | UCS-2 | 134 | 3 |
| 160 emoji | `😀` x160 | UCS-2 | 320 | 5 |
| NFD o-diaeresis | `ö` | UCS-2 | 2 | 1 |
| typographic apostrophe, quotes, dash | `’“”—` | UCS-2 | 4 | 1 |
| tab | `a\tb` | UCS-2 | 3 | 1 |
| backtick | `` ` `` | UCS-2 | 1 | 1 |
| no-break space | `a\u00a0b` | UCS-2 | 3 | 1 |

- [ ] **Step 2: Write the failing test**

```ts
it.each(fixture.map((c) => [c.name, c] as const))('%s', (_n, c) => {
  expect(smsSize(c.text)).toEqual({ encoding: c.encoding, units: c.units, segments: c.segments })
})

it('has the whole alphabet: 126 basic characters (without ESC and 0x09, D4) and 10 extension ones, no overlap', () => {
  expect(new Set(GSM7_BASIC).size).toBe(126)
  expect([...GSM7_BASIC]).toHaveLength(126)
  expect(new Set(GSM7_EXTENSION).size).toBe(10)
  expect([...GSM7_EXTENSION].filter((c) => GSM7_BASIC.includes(c))).toEqual([])
})

// https://unicode.org/Public/MAPPINGS/ETSI/GSM0338.TXT, table 2.0, in GSM code
// order, without 0x09 (D4) and 0x1B (the escape).
it('matches the published mapping code point by code point', () => {
  const cp = (s: string) => [...s].map((c) => c.codePointAt(0)!)
  const range = (a: number, b: number) => Array.from({ length: b - a + 1 }, (_, i) => a + i)
  expect(cp(GSM7_BASIC)).toEqual([
    0x40, 0xa3, 0x24, 0xa5, 0xe8, 0xe9, 0xf9, 0xec, 0xf2, 0x0a, 0xd8, 0xf8, 0x0d, 0xc5, 0xe5,
    0x394, 0x5f, 0x3a6, 0x393, 0x39b, 0x3a9, 0x3a0, 0x3a8, 0x3a3, 0x398, 0x39e,
    0xc6, 0xe6, 0xdf, 0xc9, 0x20, 0x21, 0x22, 0x23, 0xa4, ...range(0x25, 0x3f),
    0xa1, ...range(0x41, 0x5a), 0xc4, 0xd6, 0xd1, 0xdc, 0xa7,
    0xbf, ...range(0x61, 0x7a), 0xe4, 0xf6, 0xf1, 0xfc, 0xe0,
  ])
  expect(cp(GSM7_EXTENSION)).toEqual([0x0c, 0x5e, 0x7b, 0x7d, 0x5c, 0x5b, 0x7e, 0x5d, 0x7c, 0x20ac])
})
```

- [ ] **Step 3: Run, expect FAIL** (module not found): `cd frontend && npm ci && npx vitest run src/lib/sms`

- [ ] **Step 4: Implement.** The tables, in code order:

```ts
export const GSM7_BASIC = '@£$¥èéùìò\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !"#¤%&\'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà'
export const GSM7_EXTENSION = '\f^{}\\[~]|€'
```

`smsSize` iterates code points. GSM-7 only if every one is in either table; cost per character is 1 or 2 (extension), or in UCS-2 its UTF-16 length. If total fits the single size: 1 segment (0 for empty); otherwise pack greedily into 153/67, starting a new segment when the next character does not fit.

- [ ] **Step 5: Run, expect PASS.**
- [ ] **Step 6: Mutations, each must fail a named case, then revert:** add `ç` or `Ç` to the basic table; mistype one table character (`ò` as `ó`); extension cost 1; replace greedy packing by `Math.ceil`; 153 → 160; 67 → 70; count code points instead of UTF-16 units.
- [ ] **Step 7: Commit** `feat(web): count SMS encoding and segments` (body cites ADR-0010).

### Task 2: the name range

**Files:**
- Modify: `frontend/src/lib/template.ts` (`estimateRunes`), `frontend/src/lib/sms.ts`
- Test: `frontend/src/lib/sms.test.ts`

**Interfaces:**
- Consumes: `smsSize`.
- Produces: `fillFirstName(s: string, filler: string): string` in `template.ts` (the existing regex; `estimateRunes` uses it); `smsEstimate(template: string, names: number): { plain: SmsSize; wide: SmsSize | null }` in `sms.ts`. `plain` fills with `'x'.repeat(names)`, `wide` with `'ş'.repeat(names)`; `wide` is `null` when encoding and segments equal `plain`'s.

- [ ] **Step 1: Failing tests**

```ts
it('gives both results when the name decides the encoding', () => {
  expect(smsEstimate('Hi {{first_name}}!' + 'a'.repeat(60), 10)).toEqual({
    plain: { encoding: 'GSM-7', units: 74, segments: 1 },
    wide: { encoding: 'UCS-2', units: 74, segments: 2 },
  })
})
it('gives one result when the copy is already UCS-2, or has no variable', () => {
  expect(smsEstimate('ş {{first_name}}', 10).wide).toBeNull()
  expect(smsEstimate('hello', 10).wide).toBeNull()
})
it('counts the name at the given length, spaced form too', () => {
  expect(smsEstimate('{{ first_name }}', 25).plain.units).toBe(25)
})
it('counts an unknown or unclosed variable as typed, braces costing 2', () => {
  expect(smsEstimate('{{city}}', 10).plain).toEqual({ encoding: 'GSM-7', units: 12, segments: 1 })
  expect(smsEstimate('{{first_name', 10).plain.units).toBe(14)
})
```

- [ ] **Step 2: RED. Step 3: implement. Step 4:** `npx vitest run src/lib` PASS, including the existing `estimateRunes` tests.
- [ ] **Step 5: Mutations:** fill `wide` with `x`; never return `null`.
- [ ] **Step 6: Commit** `feat(web): estimate SMS segments across the first-name range`.

### Task 3: the line under the SMS field

**Files:**
- Create: `frontend/src/components/SmsSegments.vue`
- Modify: `frontend/src/components/ContentStep.vue`
- Test: `frontend/src/components/ContentStep.test.ts`

**Interfaces:**
- Consumes: `smsEstimate`; `names` already computed in `ContentStep.vue`.
- Produces: `SmsSegments` with props `{ text: string; names: number }`, root `<p data-test="sms-segments" class="muted">`; renders nothing visible when the text is empty. Its id joins the SMS textarea's `aria-describedby` (only while the element exists). Not a live region.

Exact copy (`1 segment`, otherwise `N segments`):
- `Estimate: GSM-7, 1 segment.`
- `Estimate: GSM-7, 1 segment. UCS-2, 2 segments if the name has a letter outside GSM-7 (such as ş or ğ).`
- Same encoding, different counts cannot happen (equal filler length), so `wide` is always UCS-2.

Footnote, appended to the existing limits paragraph: `The SMS segment figure is an estimate for information only (it affects cost, not the limit): operators can count differently, and national language tables are not counted.`

- [ ] **Step 1: Failing tests** (existing `reviewing(over)` helper):
  - GSM copy without a variable: line is exactly `Estimate: GSM-7, 1 segment.`
  - `Hi {{first_name}}!` + 60 `a`: the two-sentence form above.
  - Typing `ş` into the field updates it to `UCS-2`.
  - A revision with `max_first_name_runes: 25` and a text that is 1 part at 10 but 2 at 25 shows 2.
  - Information only: 160 x `ş` shows `Estimate: UCS-2, 3 segments.`; `aria-invalid="false"`, no "over the limit", Approve enabled; after an edit to another 160 x `ğ`, Save enabled.
  - Empty field: no segment line, and `aria-describedby` holds no dangling id.
  - axe passes with the line shown.
- [ ] **Step 2: RED. Step 3: implement. Step 4:** `npm test && npm run typecheck` PASS (existing `Counter` assertions unchanged).
- [ ] **Step 5: Mutations:** pass `10` instead of `names`; drop the id from `aria-describedby`.
- [ ] **Step 6: Commit** `feat(web): show SMS segments under the SMS field`.

### Task 4: documents

**Files:**
- Create: `docs/adr/0010-sms-segment-counter.md` (context, D1-D5 with rejected alternatives, what the tests prove, limits)
- Modify: `DECISIONS.md` (one row with alternatives), `README.md`, `ai-sessions/README.md`

- [ ] **Step 1:** ADR limits must state: names with emoji or extension characters are not modelled; shorter names can need fewer segments than shown; real networks and providers may encode differently; nothing is verified on a real network; the figure is per message, not an audience total.
- [ ] **Step 2:** README: replace "They are not GSM-7/UCS-2 SMS segments"; replace the Known limit "Lengths are code points, not SMS segments" with the true remaining one; remove "With more time" item 3 and renumber. Example with measured numbers: the demo SMS (Turkish, UCS-2, 2 segments), checked by running `smsEstimate` on the string in `backend/internal/llm/demo.go`.
- [ ] **Step 3:** ai-sessions row: what was proposed, how verified, what the owner changed.
- [ ] **Step 4:** `make scrub-sessions`; `git diff --cached` reviewed; commit `docs: record the SMS segment counter (ADR-0010)`.

### Task 5: verification and review

- [ ] `make test` (this worktree's own ports) green, output shown.
- [ ] One fresh reviewer on the most capable model over `main..HEAD`; every accepted finding gets a RED test first.
- [ ] Stop. Report; no push, no merge.
