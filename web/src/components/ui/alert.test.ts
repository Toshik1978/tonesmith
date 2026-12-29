import { describe, expect, it } from 'vitest'

import { setTwice } from '../../testing/recipeClasses'
import { alertVariants } from './alert'

const variants = ['destructive', 'warning', 'success', 'info'] as const

const classes = (variant: (typeof variants)[number]) => alertVariants({ variant }).split(/\s+/)

describe('alertVariants', () => {
  it('gives the note, which claims nothing, when nothing is asked for', () => {
    expect(alertVariants()).toBe(alertVariants({ variant: 'info' }))
  })

  // A status is never a filled block: themes.test.ts holds its colour as text on its pale ground.
  it.each(variants)('draws %s as a pale box with a border and text of its colour', (variant) => {
    expect(classes(variant)).toEqual(
      expect.arrayContaining([
        'border',
        `border-${variant}`,
        `bg-${variant}-soft`,
        `text-${variant}`,
      ]),
    )
    expect(classes(variant)).not.toContain(`bg-${variant}`)
  })

  it.each(variants)('asks once for each property of %s', (variant) => {
    expect(setTwice(alertVariants({ variant }))).toEqual([])
  })

  it.each(variants)('wraps %s, its long words too', (variant) => {
    expect(classes(variant)).toEqual(expect.arrayContaining(['flex', 'flex-wrap', 'wrap-anywhere']))
  })

  // style.css holds a <p> of the page at 65 characters, which a box is not to be.
  it.each(variants)('makes %s as wide as its place', (variant) => {
    expect(classes(variant)).toContain('max-w-none')
  })
})
