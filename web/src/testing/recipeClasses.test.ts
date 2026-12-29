import { describe, expect, it } from 'vitest'

import { daisyClassesIn } from './recipeClasses'

const found = (classString: string) => {
  const element = document.createElement('div')
  element.className = classString

  return daisyClassesIn(element)
}

describe('daisyClassesIn', () => {
  it.each([
    'btn btn-primary btn-error btn-ghost',
    'alert alert-error alert-info alert-success alert-warning',
    'menu menu-horizontal menu-active lg:menu-vertical',
    'link link-hover input textarea select file-input checkbox toggle radio',
    'badge badge-neutral table table-zebra loading loading-spinner join join-item',
    'fieldset fieldset-legend label',
    'bg-base-100 border-base-300 text-base-content/70 hover:bg-base-200',
    'text-error border-error bg-error/10 text-secondary bg-neutral text-neutral-content',
    'border-tint bg-tint text-tint-content text-primary-content text-accent-content',
    'rounded-box rounded-field rounded-selector sm:rounded-box',
  ])('finds every class of "%s"', (classString) => {
    expect(found(classString)).toEqual(classString.split(' '))
  })

  it.each([
    'table-cell sm:table-cell table-auto table-fixed table-row select-none select-all',
    'text-primary bg-accent text-accent-foreground bg-primary text-primary-foreground',
    'border-input bg-background text-muted-foreground bg-muted border-border text-destructive',
    'bg-destructive-soft text-warning border-info accent-primary outline-ring',
    'content-center justify-content-center rounded-lg rounded-md inline-flex title-page',
    'read-only:bg-muted aria-invalid:border-destructive sr-only wrap-anywhere underline',
  ])('lets every class of "%s" pass', (classString) => {
    expect(found(classString)).toEqual([])
  })

  it('looks at the element and at those inside it', () => {
    const root = document.createElement('div')
    root.innerHTML = '<p class="alert"><a class="link">a</a></p>'

    expect(daisyClassesIn(root)).toEqual(['alert', 'link'])
  })
})
