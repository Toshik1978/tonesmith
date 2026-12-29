import { readdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// The guard against the classes of DaisyUI, the component kit the app had before its own recipes (components/ui). The
// package is gone, so such a class gives an element no look. It reads the text of every attribute that holds classes,
// and knows only the names that are no utility of Tailwind and no ordinary word of an expression, such as label.
const attribute = /[\s:-]class="([^"]*)"/g
const daisy = new RegExp(
  String.raw`(?<![\w-])(?:` +
    [
      String.raw`(?:btn|menu|modal|fieldset|navbar)(?:-[a-z]+)*`,
      '(?:alert|badge|link|input|select|textarea|checkbox|radio|toggle)-(?:primary|secondary|neutral|info|success|warning|error|ghost|outline|soft|hover|xs|sm|md|lg|xl)',
      'card-(?:body|title|actions)|loading-spinner|table-zebra|join-item|rounded-(?:box|field|selector)',
      // A colour of its theme in a utility.
      '(?:bg|text|border|ring|outline|fill|stroke)-(?:base-(?:100|200|300|content)|(?:error|neutral|secondary)(?:-content)?|(?:primary|accent|info|success|warning)-content)',
    ].join('|') +
    String.raw`)(?![\w-])`,
  'g',
)

const forbiddenIn = (source: string) =>
  [...source.matchAll(attribute)].flatMap(([, classes = '']) => classes.match(daisy) ?? [])

describe('the guard against classes of DaisyUI', () => {
  it('finds one in every attribute that holds classes, and lets utilities and words pass', () => {
    const bad = `<a class="btn lg:bg-base-200" :class="{ 'alert-error': no }" active-class="menu-active">`
    expect(forbiddenIn(bad)).toEqual(['btn', 'bg-base-200', 'alert-error', 'menu-active'])
    const good = `<p role="alert" class="text-base text-destructive" :class="[alertVariants(), badge, label]">`
    expect(forbiddenIn(good)).toEqual([])
  })

  it('finds none in the Vue files of the app', () => {
    // Vitest runs from the web directory.
    const root = resolve('src')
    const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter((file) =>
      file.endsWith('.vue'),
    )
    expect(files).toContain('App.vue')

    const used = files.flatMap((file) =>
      forbiddenIn(readFileSync(join(root, file), 'utf8')).map((name) => `${file}: ${name}`),
    )
    expect(used).toEqual([])
  })
})
