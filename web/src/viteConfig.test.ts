// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { resolveConfig } from 'vite'

// The content security policy of the service says font-src 'self', which forbids a font as a data: address. Vite makes
// one of every file below its limit unless it is told not to, and the smallest character sets of a font can be that small.
describe('the Vite build', () => {
  async function inlineLimit() {
    const { build } = await resolveConfig(
      { configFile: 'vite.config.ts', logLevel: 'silent' },
      'build',
    )
    const limit = build.assetsInlineLimit
    if (typeof limit !== 'function')
      throw new Error(`assetsInlineLimit is ${limit}, not a function`)
    return limit
  }

  it.each(['woff2', 'woff', 'ttf', 'otf', 'eot'])(
    'never turns a .%s font into a data: address',
    async (extension) => {
      const limit = await inlineLimit()

      expect(limit(`/fonts/small.${extension}`, Buffer.alloc(1))).toBe(false)
    },
  )

  it('leaves every other file to the limit of Vite', async () => {
    const limit = await inlineLimit()

    expect(limit('/images/small.svg', Buffer.alloc(1))).toBeUndefined()
  })
})
