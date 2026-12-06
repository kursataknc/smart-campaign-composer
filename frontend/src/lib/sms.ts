// How a text would travel as SMS: which encoding it needs and how many segments
// it takes (ADR-0010). An estimate for information only: the product limit stays
// 160 code points (runes.ts).

import { fillFirstName } from './template'

// GSM 03.38 default alphabet in code order, without ESC and without 0x09, where
// sources disagree between Ç and ç: both count as outside GSM-7 (ADR-0010 D4).
export const GSM7_BASIC = '@£$¥èéùìò\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !"#¤%&\'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà'
// The extension table: each of these is sent as ESC plus a code.
export const GSM7_EXTENSION = '\f^{}\\[~]|€'

export type SmsEncoding = 'GSM-7' | 'UCS-2'

export interface SmsSize {
  encoding: SmsEncoding
  units: number // septets for GSM-7, UTF-16 code units for UCS-2
  segments: number
}

// Units that fit one message alone, and each part of a concatenated one.
const ROOM = { 'GSM-7': { single: 160, part: 153 }, 'UCS-2': { single: 70, part: 67 } } as const

const basic = new Set(GSM7_BASIC)
const extension = new Set(GSM7_EXTENSION)

export function smsSize(text: string): SmsSize {
  const chars = [...text]
  const encoding: SmsEncoding = chars.every((c) => basic.has(c) || extension.has(c)) ? 'GSM-7' : 'UCS-2'
  const costs = chars.map((c) => (encoding === 'UCS-2' ? c.length : extension.has(c) ? 2 : 1))
  const units = costs.reduce((sum, n) => sum + n, 0)
  const room = ROOM[encoding]
  if (units <= room.single) return { encoding, units, segments: units === 0 ? 0 : 1 }
  // An escape pair or a surrogate pair is not split, so a part can be left short.
  let segments = 1
  let used = 0
  for (const cost of costs) {
    if (used + cost > room.part) {
      segments++
      used = 0
    }
    used += cost
  }
  return { encoding, units, segments }
}

// smsEstimate counts a template for a first name of `names` characters. The
// browser knows only that length, and the letters decide the encoding, so the
// name is counted twice: inside GSM-7 (plain) and outside it (wide). wide is
// null when it would say the same.
export function smsEstimate(template: string, names: number): { plain: SmsSize; wide: SmsSize | null } {
  const plain = smsSize(fillFirstName(template, 'x'.repeat(names)))
  const wide = smsSize(fillFirstName(template, 'ş'.repeat(names)))
  const same = wide.encoding === plain.encoding && wide.segments === plain.segments
  return { plain, wide: same ? null : wide }
}
