// Design tokens as typed constants. styles/tokens.css repeats the same values
// as CSS custom properties; tokens.test.ts fails when the two drift apart and
// when any text/background pair is below WCAG AA.
export interface Palette {
  bg: string
  surface: string
  text: string
  muted: string
  accent: string
  onAccent: string
  danger: string
  dangerBg: string
  warn: string
  warnBg: string
  ok: string
  okBg: string
  border: string
  focus: string
}

export const light: Palette = {
  bg: '#f5f6fa',
  surface: '#ffffff',
  text: '#172033',
  muted: '#4b5565',
  accent: '#1d4ed8',
  onAccent: '#ffffff',
  danger: '#b42318',
  dangerBg: '#fef3f2',
  warn: '#8a4b00',
  warnBg: '#fff6e5',
  ok: '#067647',
  okBg: '#ecfdf3',
  border: '#6b7280',
  focus: '#1d4ed8',
}

export const dark: Palette = {
  bg: '#0e131b',
  surface: '#161d28',
  text: '#e7ebf2',
  muted: '#b3bccb',
  accent: '#7ea6ff',
  onAccent: '#0b1220',
  danger: '#ff9b92',
  dangerBg: '#3a1613',
  warn: '#ffc46b',
  warnBg: '#33260a',
  ok: '#6ee7a8',
  okBg: '#0f2e1f',
  border: '#8793a6',
  focus: '#7ea6ff',
}

// [foreground, background, minimum ratio]
export const textPairs: [keyof Palette, keyof Palette, number][] = [
  ['text', 'bg', 4.5],
  ['text', 'surface', 4.5],
  ['muted', 'bg', 4.5],
  ['muted', 'surface', 4.5],
  ['accent', 'surface', 4.5],
  ['accent', 'bg', 4.5],
  ['onAccent', 'accent', 4.5],
  ['danger', 'dangerBg', 4.5],
  ['danger', 'surface', 4.5],
  ['warn', 'warnBg', 4.5],
  ['warn', 'surface', 4.5],
  ['ok', 'okBg', 4.5],
  ['border', 'surface', 3],
  ['border', 'bg', 3],
  ['focus', 'surface', 3],
  ['focus', 'bg', 3],
]
