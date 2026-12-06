# ADR-0010: SMS segment estimate (GSM-7/UCS-2)

Status: accepted (2026-12-06)

## Context
The case sets the SMS limit at 160 characters, which this project counts in Unicode code points (ADR-0008 D3). On a real network the cost of an SMS depends on its encoding: GSM-7 fits 160 characters in one message (153 per part when longer), anything else is sent as UCS-2 with 70 (67 per part). Turkish copy often leaves GSM-7, so a text inside the limit can cost several messages. Plan: `docs/superpowers/plans/2026-12-06-phase-11-sms-segments.md`.

## Decision
The browser shows an **estimate** under the SMS field. It is information only: the 160 limit, Save, Approve, the API and the backend are unchanged. The line starts with "Estimate:" and the footnote says operators can count differently and national language tables are not counted.

- **D1 `{{first_name}}` is counted twice.** The browser knows only the length of the longest name (ADR-0008), not its letters, and the letters decide the encoding. The name is counted as that many GSM-7 letters and as that many letters outside GSM-7; both results are shown when they differ. Rejected: only the worst case (a template with the variable could never read GSM-7); only the optimistic case (understates cost); per-recipient segments computed by the server at approval (API change and storage for an informational figure).
- **D2 No Go counter.** Nothing on the server uses segments. The fixture is `frontend/src/lib/sms.fixture.json`; its numbers were worked out from the character tables, not by the code under test. Rejected: a Go twin reading a shared fixture as `runes.json` does (production code with no caller).
- **D3 Parts are filled character by character.** An extension character (two septets) and a surrogate pair (two units) are not split, so `€` x 153 is 3 parts, not 2. Rejected: `ceil(units / part size)`.
- **D4 Neither `Ç` nor `ç` counts as GSM-7. This one is uncertain.** The text of the standard (3GPP TS 23.038 / GSM 03.38) was **not read**. The source used, Unicode's [GSM0338.TXT](https://unicode.org/Public/MAPPINGS/ETSI/GSM0338.TXT) (table 2.0), maps 0x09 to small `ç` and notes that the specification shows a capital `Ç`: the sources disagree. The estimate is deliberately on the expensive side: it does not understate for either letter, and it overstates for whichever one a given network does accept. Rejected: `Ç` only (understates for `Ç` where an encoder follows the Unicode mapping); `ç` only (the mirror image); both (understates for one of the two on either kind of encoder).
- **D5 Not modelled:** the Turkish national language shift tables (they need a user data header and operator and handset support; the mock provider has no such thing) and providers that transliterate.

Turkish letters: `ö Ö ü Ü` stay in GSM-7; `ş Ş ğ Ğ ı İ` force UCS-2, and `Ç ç` are counted that way here (D4). So does the fallback name `Müşterimiz`, and typographic punctuation (`’ “ ” —`).

## What the tests prove (and do not)
- The fixture covers each Turkish letter, every extension character, the 160/161, 70/71 and multi-part boundaries, pairs on a boundary, decomposed letters and look-alikes (tab, backtick, no-break space). The tables are compared code point by code point with the numbers listed in the test from GSM0338.TXT (0x09 and the escape left out).
- Deliberate mutations (`ç` added, `Ç` added, one table character mistyped, extension cost 1, `ceil`, 160 for 153, 70 for 67, code points for UTF-16 units, the wide name filled with `x`, identical results not merged, the name length fixed at 10, the description id dropped) each turned a named test red.
- Nothing was sent over a real network, and no operator or provider was asked how it counts.

## Known limits
- Names containing emoji or extension characters are not modelled.
- The figure is for a name as long as the longest one; shorter names can need fewer parts.
- The name length is the one stored with the revision (ADR-0008, same gap as the character counter).
- It is per message, not a total for the audience, and it is not shown after approval.
