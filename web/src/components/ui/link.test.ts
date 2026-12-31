import { describe, expect, it } from 'vitest'

import { setTwice } from '../../testing/recipeClasses'
import { blockLinkClass, linkClass } from './link'

describe('the recipe of a link that stands alone', () => {
  it('looks as a link in text, is a 44 px target and shows the focus as a button does', () => {
    expect(linkClass.split(' ')).toEqual(
      expect.arrayContaining([
        'min-h-11',
        'text-primary',
        'underline',
        'focus-visible:outline-2',
        'focus-visible:outline-offset-2',
        'focus-visible:outline-ring',
      ]),
    )
  })

  it('has the colour of the text on a filled block, for its focus outline too', () => {
    const classes = blockLinkClass.split(' ')
    expect(classes).toEqual(
      expect.arrayContaining([
        'min-h-11',
        'underline',
        'focus-visible:outline-2',
        'focus-visible:outline-current',
      ]),
    )
    expect(classes).not.toContain('text-primary')
    expect(classes).not.toContain('focus-visible:outline-ring')
  })

  it('asks once for each property', () => {
    expect(setTwice(linkClass)).toEqual([])
    expect(setTwice(blockLinkClass)).toEqual([])
  })
})
