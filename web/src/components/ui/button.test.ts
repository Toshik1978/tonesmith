import { describe, expect, it } from 'vitest'

import { setTwice } from '../../testing/recipeClasses'
import { buttonVariants } from './button'

const variants = ['default', 'destructive', 'outline', 'ghost', 'link'] as const
const sizes = ['default', 'icon'] as const
const combinations = variants.flatMap((variant) => sizes.map((size) => ({ variant, size })))

const classes = (options?: Parameters<typeof buttonVariants>[0]) =>
  buttonVariants(options).split(/\s+/)

// under gives the classes that apply in one state, without the name of the state.
const under = (all: string[], state: string) =>
  all.filter((name) => name.startsWith(`${state}:`)).map((name) => name.slice(state.length + 1))

describe('buttonVariants', () => {
  it('gives the ordinary size of the main action when nothing is asked for', () => {
    expect(buttonVariants()).toBe(buttonVariants({ variant: 'default', size: 'default' }))
  })

  it('gives each variant a look of its own', () => {
    const looks = new Set(variants.map((variant) => buttonVariants({ variant })))

    expect(looks.size).toBe(variants.length)
  })

  it.each(combinations)('makes $variant of size $size 44 px high and lets text wrap', (options) => {
    expect(classes(options)).toContain('min-h-11')
    expect(classes(options)).not.toContain('whitespace-nowrap')
  })

  it.each(combinations)('asks once for each property of $variant of size $size', (options) => {
    expect(setTwice(buttonVariants(options))).toEqual([])
  })

  it('gives the outline button the border of input', () => {
    expect(classes({ variant: 'outline' })).toContain('border-input')
  })

  it('makes an icon button as wide as it is high', () => {
    expect(classes({ size: 'icon' })).toContain('min-w-11')
  })

  it.each(combinations)(
    'draws $variant of size $size the same whether disabled or aria-disabled',
    (options) => {
      const disabled = under(classes(options), 'disabled')

      expect(disabled).not.toHaveLength(0)
      expect(under(classes(options), 'aria-disabled')).toEqual(disabled)
    },
  )

  // v-unavailable ignores the press itself, and the button has to take it to keep the focus.
  it.each(combinations)('lets $variant of size $size take the press', (options) => {
    expect(buttonVariants(options)).not.toContain('pointer-events-none')
  })
})
