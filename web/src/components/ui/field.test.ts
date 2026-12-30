import { describe, expect, it } from 'vitest'

import { setTwice } from '../../testing/recipeClasses'
import {
  checkboxClass,
  fileInputClass,
  inputClass,
  radioClass,
  selectClass,
  textareaClass,
} from './field'

const boxes = {
  input: inputClass,
  textarea: textareaClass,
  select: selectClass,
  'file input': fileInputClass,
}
const marks = { checkbox: checkboxClass, radio: radioClass }

const classes = (classString: string) => classString.split(/\s+/)

describe.each(Object.entries({ ...boxes, ...marks }))('the %s recipe', (_, recipe) => {
  it('asks once for each property', () => {
    expect(setTwice(recipe)).toEqual([])
  })

  it('shows the focus as a button does', () => {
    expect(classes(recipe)).toEqual(
      expect.arrayContaining([
        'focus-visible:outline-2',
        'focus-visible:outline-offset-2',
        'focus-visible:outline-ring',
      ]),
    )
  })
})

describe.each(Object.entries(boxes))('the box of the %s recipe', (_, recipe) => {
  it('is at least 44 px high and as wide as its place', () => {
    expect(classes(recipe)).toEqual(expect.arrayContaining(['min-h-11', 'w-full', 'min-w-0']))
  })

  // A phone zooms in on a field with smaller text.
  it('has text of 1rem', () => {
    expect(classes(recipe)).toContain('text-base')
    expect(classes(recipe)).not.toContain('text-sm')
  })

  it('has the border of input on the ground of the page', () => {
    expect(classes(recipe)).toEqual(
      expect.arrayContaining([
        'rounded-md',
        'border',
        'border-input',
        'bg-background',
        'text-foreground',
      ]),
    )
  })

  it('has a border in destructive when it is refused', () => {
    expect(classes(recipe)).toContain('aria-invalid:border-destructive')
  })
})

describe('a text that is read only', () => {
  it.each([inputClass, textareaClass])('stands on muted', (recipe) => {
    expect(classes(recipe)).toContain('read-only:bg-muted')
  })

  // To CSS a select and a file input are always read only.
  it.each([selectClass, fileInputClass])('is not asked of what CSS calls so anyway', (recipe) => {
    expect(recipe).not.toContain('read-only:')
  })
})

describe('the select recipe', () => {
  // The arrow of the browser stands at the border, whatever the padding.
  it('draws its own arrow and keeps the text clear of it', () => {
    expect(classes(selectClass)).toEqual(expect.arrayContaining(['select-arrow', 'pl-3', 'pr-10']))
  })
})

describe('the text recipes', () => {
  it.each([inputClass, textareaClass])('draw a placeholder in muted-foreground', (recipe) => {
    expect(classes(recipe)).toContain('placeholder:text-muted-foreground')
  })
})

describe.each(Object.entries(marks))('the mark of the %s recipe', (_, recipe) => {
  // The browser draws it; the 44 px are those of the label around it.
  it('keeps the drawing of the browser in primary', () => {
    expect(classes(recipe)).toEqual(expect.arrayContaining(['accent-primary', 'size-5']))
    expect(recipe).not.toContain('appearance-none')
  })
})
