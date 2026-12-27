import { describe, expect, it } from 'vitest'

import { alternatives } from './alternatives'

describe('the words for one of several', () => {
  it.each([
    [[], ''],
    [['a'], 'a'],
    [['a', 'b'], 'a or b'],
    [['a', 'b', 'c'], 'a, b or c'],
  ])('joins %j', (items, words) => {
    expect(alternatives(items)).toBe(words)
  })

  it('takes another last word', () => {
    expect(alternatives(['a', 'b', 'c'], ', or with ')).toBe('a, b, or with c')
  })
})
