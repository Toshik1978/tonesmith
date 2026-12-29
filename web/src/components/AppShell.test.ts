import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'

import { apiKey } from '../api/client'
import { stubApi, versionResponse } from '../testing/apiStub'
import { daisyClassesIn } from '../testing/recipeClasses'
import { shellRouter } from '../testing/shellRouter'
import AppShell from './AppShell.vue'

enableAutoUnmount(afterEach)

describe('application shell', () => {
  it('puts the top bar above the main area that holds the page', () => {
    const { client } = stubApi({ 'GET /api/v1/version': versionResponse })
    const wrapper = mount(AppShell, {
      slots: { default: '<p>The page</p>' },
      global: { plugins: [shellRouter()], provide: { [apiKey as symbol]: client } },
    })

    expect(wrapper.classes()).toEqual(expect.arrayContaining(['bg-background', 'text-foreground']))
    expect(daisyClassesIn(wrapper.element)).toEqual([])
    const main = wrapper.get('main')
    expect(main.text()).toBe('The page')
    expect(
      wrapper.get('header').element.compareDocumentPosition(main.element) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('leaves the space of the bottom bar free below the page', () => {
    const { client } = stubApi({ 'GET /api/v1/version': versionResponse })
    const wrapper = mount(AppShell, {
      global: { plugins: [shellRouter()], provide: { [apiKey as symbol]: client } },
    })

    const padding = wrapper
      .get('main')
      .classes()
      .filter((name) => /^p[xytrbl]?-/.test(name))
    expect(padding).toEqual(['px-4', 'pt-4', 'pb-[calc(var(--bottom-bar)+1rem)]'])
  })
})
