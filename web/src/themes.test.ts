import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Vitest runs from the web directory.
const stylesheet = readFileSync(resolve('src/style.css'), 'utf8')

// The themes are declared in style.css with DaisyUI's theme plugin. They use hex colours, so the contrast the
// tests compute is exactly the contrast the browser renders.
interface Theme {
  flags: Record<string, string>
  colors: Record<string, string>
}

function themes(): Record<string, Theme> {
  const result: Record<string, Theme> = {}
  for (const block of stylesheet.matchAll(/@plugin\s+['"]daisyui\/theme['"]\s*\{([^}]*)\}/g)) {
    const theme: Theme = { flags: {}, colors: {} }
    for (const [, property, value] of block[1]!.matchAll(/([\w-]+)\s*:\s*([^;]+);/g)) {
      if (property!.startsWith('--color-')) {
        theme.colors[property!.slice('--color-'.length)] = value!.trim()
      } else {
        theme.flags[property!] = value!.trim().replace(/^['"]|['"]$/g, '')
      }
    }
    result[theme.flags.name!] = theme
  }

  return result
}

// luminance is the WCAG 2 relative luminance of a #rrggbb colour.
function luminance(hex: string): number {
  expect(hex, 'colours must be six-digit hex values').toMatch(/^#[0-9a-f]{6}$/i)
  const [r, g, b] = [1, 3, 5].map((start) => {
    const channel = parseInt(hex.slice(start, start + 2), 16) / 255

    return channel <= 0.03928 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
  })

  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}

function contrast(foreground: string, background: string): number {
  const [lighter, darker] = [luminance(foreground), luminance(background)].sort((a, b) => b - a)

  return (lighter! + 0.05) / (darker! + 0.05)
}

// textPairs are every combination of text and background the interface renders: body text on the three surfaces,
// the accent as link and outline text on the surfaces, the error colour as the text of a message on the surfaces, the
// warning colour as the text of a counter near its limit on the page, text and links on a tinted box, and each colour's own -content text on the colour.
// info and success appear only as a background with their -content text.
const accentRoles = [
  'primary',
  'secondary',
  'accent',
  'tint',
  'neutral',
  'info',
  'success',
  'warning',
  'error',
]
const surfaces = ['base-100', 'base-200', 'base-300']
const textPairs: [string, string][] = [
  ...surfaces.map((surface): [string, string] => ['base-content', surface]),
  ...surfaces.map((surface): [string, string] => ['primary', surface]),
  ...surfaces.map((surface): [string, string] => ['error', surface]),
  ['warning', 'base-100'],
  ['base-content', 'tint'],
  ['primary', 'tint'],
  ...accentRoles.map((role): [string, string] => [`${role}-content`, role]),
]

describe('themes', () => {
  it('define the light theme as the default and the dark theme for devices that prefer dark', () => {
    const { 'tonesmith-light': light, 'tonesmith-dark': dark } = themes()

    expect(light?.flags).toMatchObject({ default: 'true', 'color-scheme': 'light' })
    expect(light?.flags.prefersdark).not.toBe('true')
    expect(dark?.flags).toMatchObject({ prefersdark: 'true', 'color-scheme': 'dark' })
    expect(dark?.flags.default).not.toBe('true')
  })

  it('turn off the stock DaisyUI themes so only the two ToneSmith themes exist', () => {
    expect(stylesheet).toMatch(/@plugin\s+['"]daisyui['"]\s*\{[^}]*themes:\s*false/)
    expect(Object.keys(themes()).sort()).toEqual(['tonesmith-dark', 'tonesmith-light'])
  })

  for (const name of ['tonesmith-light', 'tonesmith-dark']) {
    describe(name, () => {
      it('defines every colour the contrast pairs use', () => {
        const colors = themes()[name]?.colors ?? {}

        for (const role of [
          ...surfaces,
          'base-content',
          ...accentRoles,
          ...accentRoles.map((r) => `${r}-content`),
        ]) {
          expect(colors, role).toHaveProperty(role)
        }
      })

      it.each(textPairs)('%s text on %s reaches a 4.5:1 contrast ratio', (text, background) => {
        const colors = themes()[name]!.colors

        expect(contrast(colors[text]!, colors[background]!)).toBeGreaterThanOrEqual(4.5)
      })
    })
  }
})
