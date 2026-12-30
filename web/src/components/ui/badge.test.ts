import { describe, expect, it } from 'vitest'

import { setTwice } from '../../testing/recipeClasses'
import { badgeVariants } from './badge'

const variants = ['neutral', 'accent', 'plain'] as const

const classes = (variant: (typeof variants)[number]) => badgeVariants({ variant }).split(/\s+/)

describe('badgeVariants', () => {
  it('gives the neutral badge when nothing is asked for', () => {
    expect(badgeVariants()).toBe(badgeVariants({ variant: 'neutral' }))
  })

  it('draws the neutral badge on muted', () => {
    expect(classes('neutral')).toEqual(expect.arrayContaining(['bg-muted', 'text-foreground']))
  })

  it('draws the accent badge on accent with its own text', () => {
    expect(classes('accent')).toEqual(
      expect.arrayContaining(['bg-accent', 'text-accent-foreground']),
    )
  })

  // For a place that has the accent ground itself.
  it('draws the plain badge on the background of the page', () => {
    expect(classes('plain')).toEqual(expect.arrayContaining(['bg-background', 'text-foreground']))
  })

  it.each(variants)('asks once for each property of %s', (variant) => {
    expect(setTwice(badgeVariants({ variant }))).toEqual([])
  })

  it.each(variants)('lets a long %s badge wrap inside its place', (variant) => {
    expect(classes(variant)).toEqual(expect.arrayContaining(['max-w-full', 'wrap-anywhere']))
    expect(classes(variant)).not.toContain('whitespace-nowrap')
  })

  // 0.875rem is the smallest text of the design (002/data-model.md, "Shapes and type").
  it.each(variants)('gives %s the small text, not a smaller one', (variant) => {
    expect(classes(variant)).toContain('text-sm')
    expect(classes(variant)).not.toContain('text-xs')
  })

  // A badge is not a control, so the 44 px of a control are not asked of it.
  it.each(variants)('keeps %s as low as its text', (variant) => {
    expect(classes(variant)).not.toContain('min-h-11')
  })
})
