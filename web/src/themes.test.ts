import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Vitest runs from the web directory.
const stylesheet = readFileSync(resolve('src/style.css'), 'utf8')
const html = readFileSync(resolve('index.html'), 'utf8')

// style.css declares each colour token once, with its value for the light and for the dark theme. They are hex colours,
// so what the tests compute is exactly what the browser renders.
const themes = ['light', 'dark'] as const
type Theme = (typeof themes)[number]

const declarations = [...stylesheet.matchAll(/^\s*--color-([\w-]+):\s*([^;]+);/gm)].map(
  ([, name, value]) => ({ name: name!, value: value!.trim() }),
)

// A token is a colour with values of its own; a reference gives a name of DaisyUI the value of a token.
const tokens = declarations.filter(({ value }) => !value.startsWith('var('))
const references = new Map(
  declarations
    .filter(({ value }) => value.startsWith('var('))
    .map(({ name, value }) => [name, /^var\(--color-([\w-]+)\)$/.exec(value)?.[1]]),
)

function colour(name: string, theme: Theme): string {
  const token = references.get(name) ?? name
  const value = tokens.find((declared) => declared.name === token)?.value ?? ''
  const pair = /^light-dark\(\s*(#[0-9a-f]{6}),\s*(#[0-9a-f]{6})\s*\)$/i.exec(value)
  expect(pair, `${name} must be light-dark() of two six-digit hex values`).not.toBeNull()

  return pair![theme === 'light' ? 1 : 2]!
}

// channels are the linear sRGB channels of a #rrggbb colour.
function channels(hex: string): [number, number, number] {
  const [r, g, b] = [1, 3, 5].map((start) => {
    const channel = parseInt(hex.slice(start, start + 2), 16) / 255

    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
  })

  return [r!, g!, b!]
}

// contrast is the contrast ratio of WCAG 2.
function contrast(first: string, second: string): number {
  const [lighter, darker] = [first, second]
    .map((hex) => {
      const [r, g, b] = channels(hex)

      return 0.2126 * r + 0.7152 * g + 0.0722 * b
    })
    .sort((a, b) => b - a)

  return (lighter! + 0.05) / (darker! + 0.05)
}

// oklab is the colour in OKLab, where the distance of two colours is about as large as it looks.
function oklab(hex: string): number[] {
  const [r, g, b] = channels(hex)
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b)
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b)
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b)

  return [
    0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  ]
}

const distance = (first: string, second: string) => {
  const other = oklab(second)

  return 100 * Math.hypot(...oklab(first).map((value, axis) => value - other[axis]!))
}

const statuses = ['destructive', 'warning', 'success', 'info']
const kinds = ['tab', 'lesson', 'rig', 'track', 'book', 'note']

const names = [
  'background',
  'foreground',
  'muted',
  'muted-foreground',
  'border',
  'input',
  'primary',
  'primary-foreground',
  'accent',
  'accent-foreground',
  'ring',
  ...statuses,
  'destructive-foreground',
  ...statuses.map((status) => `${status}-soft`),
  ...kinds.flatMap((kind) => [`kind-${kind}`, `kind-${kind}-foreground`, `kind-${kind}-line`]),
]

// Text and what it stands on: 4.5:1.
const textPairs: [string, string][] = [
  ...['foreground', 'muted-foreground', 'primary', ...statuses].flatMap((text) =>
    ['background', 'muted'].map((ground): [string, string] => [text, ground]),
  ),
  ...statuses.flatMap((status): [string, string][] => [
    ['foreground', `${status}-soft`],
    [status, `${status}-soft`],
  ]),
  ['foreground', 'accent'],
  ['primary', 'accent'],
  ...['primary', 'accent', 'destructive', ...kinds.map((kind) => `kind-${kind}`)].map(
    (fill): [string, string] => [`${fill}-foreground`, fill],
  ),
]

// Lines and borders that carry a meaning, on the page: 3:1.
const lines = ['input', 'ring', ...kinds.map((kind) => `kind-${kind}-line`)]

const kindPairs = kinds.flatMap((first, index) =>
  kinds.slice(index + 1).map((second): [string, string] => [first, second]),
)

// What DaisyUI draws on a page: its text colour on the fill of the same name.
const daisyFills = ['primary', 'accent', 'info', 'success', 'warning', 'error', 'tint']

describe('theme tokens', () => {
  it('are each declared once', () => {
    expect(tokens.map(({ name }) => name).sort()).toEqual([...names].sort())
  })

  it('give every kind of material a fill, a text on it and a line', () => {
    for (const kind of kinds) {
      for (const name of [`kind-${kind}`, `kind-${kind}-foreground`, `kind-${kind}-line`]) {
        expect(
          tokens.map((token) => token.name),
          name,
        ).toContain(name)
      }
    }
  })

  it('follow the device, unless data-theme fixes one theme', () => {
    expect(stylesheet).toMatch(/:root\s*\{[^}]*\scolor-scheme:\s*light dark;/)
    for (const theme of themes) {
      expect(stylesheet).toMatch(
        new RegExp(`\\[data-theme='tonesmith-${theme}'\\]\\s*\\{\\s*color-scheme:\\s*${theme};`),
      )
    }
  })

  it('colour the page itself', () => {
    expect(stylesheet).toMatch(/:root\s*\{[^}]*\sbackground-color:\s*var\(--color-background\);/)
    expect(stylesheet).toMatch(/:root\s*\{[^}]*\scolor:\s*var\(--color-foreground\);/)
  })

  it.each(themes)('give the browser the %s background for its own frame', (theme) => {
    const meta = new RegExp(
      `<meta name="theme-color" content="([^"]+)" media="\\(prefers-color-scheme: ${theme}\\)"`,
    ).exec(html)

    expect(meta?.[1]).toBe(colour('background', theme))
  })

  for (const theme of themes) {
    describe(`in the ${theme} theme`, () => {
      it.each(textPairs)('%s text on %s reaches 4.5:1', (text, ground) => {
        expect(contrast(colour(text, theme), colour(ground, theme))).toBeGreaterThanOrEqual(4.5)
      })

      it.each(lines)('the line %s reaches 3:1 on background', (line) => {
        expect(contrast(colour(line, theme), colour('background', theme))).toBeGreaterThanOrEqual(3)
      })

      it.each(kindPairs)('the fills of %s and %s are 10 or more apart', (first, second) => {
        expect(
          distance(colour(`kind-${first}`, theme), colour(`kind-${second}`, theme)),
        ).toBeGreaterThanOrEqual(10)
      })
    })
  }
})

// Until the pages have left DaisyUI, it takes its colours from the tokens.
describe('the colour names of DaisyUI', () => {
  it('are the only ones it has: no theme of its own or from its plugin', () => {
    expect(stylesheet).toMatch(/@plugin\s+['"]daisyui['"]\s*\{[^}]*themes:\s*false/)
    expect(stylesheet).not.toContain('daisyui/theme')
  })

  it('refer to tokens', () => {
    for (const [name, token] of references) {
      expect(names, name).toContain(token)
    }
  })

  for (const theme of themes) {
    it.each(daisyFills)(`keep their text on %s readable in the ${theme} theme`, (fill) => {
      expect(references.has(`${fill}-content`), `${fill}-content`).toBe(true)
      expect(
        contrast(colour(`${fill}-content`, theme), colour(fill, theme)),
      ).toBeGreaterThanOrEqual(4.5)
    })
  }
})
