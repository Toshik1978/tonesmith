// What the tests of a page that is made of the recipes of components/ui assert about its classes.
import { expect } from 'vitest'

import { daisyClassesIn, setTwice } from './recipeClasses'

interface Classed {
  classes: () => string[]
}

export const classesOf = (found: Classed) => found.classes().join(' ')

// each gives the classes of every element that the selector finds, of which there is at least one.
export function each(scope: { findAll: (selector: string) => Classed[] }, selector: string) {
  const found = scope.findAll(selector)
  expect(found, selector).not.toHaveLength(0)
  return found.map(classesOf)
}

// A look that is all of the recipes: no class of DaisyUI, and no property asked for twice.
export function expectNewLook(wrapper: { element: Element }) {
  expect(daisyClassesIn(wrapper.element)).toEqual([])
  for (const element of [wrapper.element, ...wrapper.element.querySelectorAll('*')]) {
    expect(setTwice(element.getAttribute('class') ?? '')).toEqual([])
  }
}
