import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'

import { apiKey } from '../api/client'
import { createTheme, themeKey } from '../composables/useTheme'
import { problem, stubApi, versionResponse } from '../testing/apiStub'
import { memoryStorage } from '../testing/memoryStorage'
import { shellRouter } from '../testing/shellRouter'
import TopBar from './TopBar.vue'

enableAutoUnmount(afterEach)

// topBar mounts the top bar on the start page, with version as the answer to the question for the version.
async function topBar(version: () => Response = versionResponse) {
  const { client } = stubApi({ 'GET /api/v1/version': version })
  const router = shellRouter()
  await router.push('/')

  const wrapper = mount(TopBar, {
    attachTo: document.body,
    global: {
      plugins: [router],
      provide: {
        [apiKey as symbol]: client,
        [themeKey as symbol]: createTheme(() => memoryStorage(), document.createElement('html')),
      },
    },
  })
  await flushPromises()

  return { wrapper, router }
}

// opened mounts the top bar and opens its menu.
async function opened(version?: () => Response) {
  const { wrapper, router } = await topBar(version)
  await menuButton(wrapper).trigger('click')

  return { wrapper, router }
}

const menuButton = (wrapper: VueWrapper) => wrapper.get('button')
const isOpen = (wrapper: VueWrapper) => wrapper.find('[data-menu]').exists()

describe('top bar', () => {
  it('shows the product name as a link home', async () => {
    const { wrapper } = await topBar()

    const name = wrapper.get('h1 a')
    expect(name.text()).toBe('ToneSmith')
    expect(name.attributes('href')).toBe('/')
    // The name beside the logo is its text alternative. src is not checked: Vite inlines a small SVG in unit tests.
    expect(name.get('img').attributes('alt')).toBe('')
  })

  it('has a menu that is closed at first', async () => {
    const { wrapper } = await topBar()

    expect(menuButton(wrapper).text()).toBe('Menu')
    expect(menuButton(wrapper).attributes('aria-expanded')).toBe('false')
    expect(isOpen(wrapper)).toBe(false)
  })

  it('opens the menu with the theme choice and the version', async () => {
    const { wrapper } = await opened()

    const button = menuButton(wrapper)
    expect(button.attributes('aria-expanded')).toBe('true')
    const menu = wrapper.get(`#${button.attributes('aria-controls')}`)
    expect(menu.get('fieldset legend').text()).toBe('Theme')
    expect(menu.text()).toContain('Version 1.2.3')
  })

  it('closes the menu on Escape and returns the focus to its button', async () => {
    const { wrapper } = await opened()
    const choice = wrapper.get<HTMLInputElement>('[data-menu] input')
    choice.element.focus()

    await choice.trigger('keydown', { key: 'Escape' })

    expect(isOpen(wrapper)).toBe(false)
    expect(document.activeElement).toBe(menuButton(wrapper).element)
  })

  it('closes the menu when the user presses elsewhere, but not inside it', async () => {
    const { wrapper } = await opened()

    wrapper.get('[data-menu]').element.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flushPromises()
    expect(isOpen(wrapper)).toBe(true)

    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flushPromises()
    expect(isOpen(wrapper)).toBe(false)
  })

  it.each([
    ['another control of the page', () => document.body.querySelector('h1 a'), false],
    ['its own button', () => document.body.querySelector('header button'), true],
    ['nothing, as when the window is left', () => null, true],
  ])('when the focus moves to %s', async (_, to, stays) => {
    const { wrapper } = await opened()

    await wrapper.get('[data-menu] input').trigger('focusout', { relatedTarget: to() })

    expect(isOpen(wrapper)).toBe(stays)
  })

  it('closes the menu after navigating', async () => {
    const { wrapper, router } = await opened()

    await router.push('/other')
    await flushPromises()

    expect(isOpen(wrapper)).toBe(false)
  })

  it.each([
    ['answers with a problem', () => problem(500, 'internal_error')],
    [
      'cannot be reached',
      () => {
        throw new TypeError('Failed to fetch')
      },
    ],
  ])('leaves the version out when the server %s', async (_, version) => {
    const { wrapper } = await opened(version)

    expect(wrapper.get('[data-menu]').text()).not.toContain('Version')
  })
})
