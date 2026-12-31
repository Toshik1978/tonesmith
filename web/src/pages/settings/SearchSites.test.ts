import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, problemWithFields, stubApi } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { expectNewLook } from '../../testing/newLook'

// What a user does to their list of sites to search for tabs: add, change, order and remove one, and go back to the list
// of the start (004/FR-015).

type Site = components['schemas']['SearchSite']
type Responder = (request: Request) => Response | Promise<Response>

const path = '/api/v1/me/search-sites'
const put = `PUT ${path}`

const tabs: Site = { name: 'Tab Shelf', url: 'https://tabs.example.com/find?q={query}' }
const riffs: Site = { name: 'Riff Barn', url: 'https://riffs.example.com/{query}' }
const web: Site = { name: 'Wide Web', url: 'https://web.example.com/?q={query}+{kind}' }
const start = [tabs, riffs, web]

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())
enableAutoUnmount(afterEach)

// opened mounts the page over a server that keeps the list it is sent, without the white space around its texts.
async function opened(sites: Site[] = start, routes: Record<string, Responder> = {}) {
  const toasts = createToasts()
  const written: (Site[] | null)[] = []
  const { client } = stubApi({
    'GET /api/v1/me': () => meResponse({ is_admin: false }),
    [`GET ${path}`]: () => Response.json({ sites }),
    ...routes,
    [put]: async (request) => {
      const { sites: sent } = (await request.clone().json()) as { sites: Site[] | null }
      written.push(sent)

      return (
        routes[put]?.(request) ??
        Response.json({
          sites: (sent ?? start).map(({ name, url }) => ({ name: name.trim(), url: url.trim() })),
        })
      )
    },
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/search-sites')
  const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
    attachTo: document.body,
    global: {
      plugins: [router],
      provide: {
        [sessionKey as symbol]: session,
        [apiKey as symbol]: client,
        [toastsKey as symbol]: toasts,
      },
    },
  })
  await flushPromises()

  const button = (name: string) => {
    const found = wrapper
      .findAll('button')
      .find((one) => (one.attributes('aria-label') ?? one.text()) === name)
    if (!found) {
      throw new Error(`no button "${name}"`)
    }

    return found
  }

  return {
    wrapper,
    router,
    written,
    button,
    press: async (name: string) => {
      const found = button(name)
      ;(found.element as HTMLElement).focus()
      await found.trigger('click')
      await flushPromises()
    },
    fill: async (name: string, url: string) => {
      await wrapper.get('input[name="name"]').setValue(name)
      await wrapper.get('input[name="url"]').setValue(url)
    },
    submit: async () => {
      wrapper.get<HTMLButtonElement>('dialog form [type="submit"]').element.focus()
      await wrapper.get('dialog form').trigger('submit')
      await flushPromises()
    },
    listed: () => wrapper.findAll('ol h4').map((one) => one.text()),
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    focused: () => {
      const active = document.activeElement

      return active?.getAttribute('aria-label') ?? active?.textContent?.trim()
    },
  }
}

const openDialog = 'dialog[open]:not([role="alertdialog"])'

describe('the list of search sites', () => {
  it('shows the sites in their order, each with its address', async () => {
    const { wrapper, listed } = await opened()

    expect(wrapper.get('h3').text()).toBe('Search sites')
    expect(listed()).toEqual(['Tab Shelf', 'Riff Barn', 'Wide Web'])
    expect(wrapper.get('ol').text()).toContain(web.url)
    expectNewLook(wrapper)
  })

  it('says when it cannot be loaded, and tries again', async () => {
    let works = false
    const { wrapper, press, listed } = await opened(start, {
      [`GET ${path}`]: () => (works ? Response.json({ sites: start }) : problem(500, 'internal')),
    })
    expect(wrapper.text()).toContain('Your search sites could not be loaded.')
    expect(wrapper.findAll('main button, ol')).toHaveLength(0)

    works = true
    await press('Try again')

    expect(listed()).toHaveLength(3)
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('leads to the sign-in page when the session ended', async () => {
    let ended = false
    const { router, press } = await opened(start, {
      'GET /api/v1/me': () =>
        ended ? problem(401, 'unauthenticated') : meResponse({ is_admin: false }),
      'GET /api/v1/auth/options': () =>
        Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
      [put]: () => problem(401, 'unauthenticated'),
    })

    ended = true
    await press('Move up: Riff Barn')

    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('says that a list is empty, and still offers a new site and the list of the start', async () => {
    const { wrapper, button } = await opened([])

    expect(wrapper.text()).toContain('No search site')
    expect(wrapper.find('ol').exists()).toBe(false)
    expect(button('Add a site').exists()).toBe(true)
    expect(button('Restore the original list').exists()).toBe(true)
  })
})

describe('the form of a site', () => {
  it('explains the two placeholders, with an example', async () => {
    const { wrapper, press } = await opened()
    await press('Add a site')

    expect(document.activeElement).toBe(wrapper.get('input[name="name"]').element)
    const url = wrapper.get('input[name="url"]')
    const hint = wrapper.get(`[id="${url.attributes('aria-describedby')}"]`).text()
    for (const words of [
      '{query}',
      'artist and title',
      '{kind}',
      '“guitar tab”',
      '“backing track”',
      '“guitar lesson”',
      'https://example.com/search?q={query}+{kind}',
    ]) {
      expect(hint).toContain(words)
    }
  })

  it('adds a site at the end, as the server keeps it', async () => {
    const page = await opened([tabs])
    await page.press('Add a site')
    await page.fill(' Riff Barn ', riffs.url)
    await page.submit()

    expect(page.written).toEqual([[tabs, { name: ' Riff Barn ', url: riffs.url }]])
    expect(page.listed()).toEqual(['Tab Shelf', 'Riff Barn'])
    expect(page.wrapper.find(openDialog).exists()).toBe(false)
    expect(page.messages()).toEqual(['success: Riff Barn is added.'])
    expect(page.focused()).toBe('Add a site')
  })

  it('changes a site in its place', async () => {
    const page = await opened()
    await page.press('Change Riff Barn')
    expect(page.wrapper.get<HTMLInputElement>('input[name="url"]').element.value).toBe(riffs.url)
    await page.fill('Riff Loft', riffs.url)
    await page.submit()

    expect(page.written).toEqual([[tabs, { ...riffs, name: 'Riff Loft' }, web]])
    expect(page.listed()).toEqual(['Tab Shelf', 'Riff Loft', 'Wide Web'])
    expect(page.messages()).toEqual(['success: Riff Loft is saved.'])
    expect(page.focused()).toBe('Change Riff Loft')
  })

  it('starts empty after a site was changed and the form closed', async () => {
    const page = await opened()
    await page.press('Change Riff Barn')
    await page.press('Cancel')
    await page.press('Add a site')

    expect(page.wrapper.get<HTMLInputElement>('input[name="name"]').element.value).toBe('')
    expect(page.written).toEqual([])
  })

  it.each([
    ['Add a site', 'sites.3.url', 'url', 422],
    ['Add a site', 'sites.3.name', 'name', 400],
    ['Change Riff Barn', 'sites.1.url', 'url', 422],
    ['Change Riff Barn', 'sites.1.name', 'name', 400],
  ])('%s: shows a refusal of %s at its field, and keeps what was typed', async (...given) => {
    const [opener, field, input, status] = given
    const page = await opened(start, {
      [put]: () =>
        problemWithFields([{ field, message: 'This cannot be kept.' }], status, 'invalid'),
    })
    await page.press(opener)
    await page.fill('Odd', 'odd')
    await page.submit()

    const refused = page.wrapper.get<HTMLInputElement>(`input[name="${input}"]`)
    expect(refused.attributes('aria-invalid')).toBe('true')
    const [error] = refused.attributes('aria-describedby')!.split(' ')
    expect(page.wrapper.get(`[id="${error}"]`).text()).toBe('This cannot be kept.')
    expect(refused.element.value.toLowerCase()).toBe('odd')
    expect(document.activeElement).toBe(refused.element)
    expect(page.wrapper.findAll('[aria-invalid="true"]')).toHaveLength(1)
    expect(page.listed()).toEqual(['Tab Shelf', 'Riff Barn', 'Wide Web'])
  })

  it('says in the form why a list that is too long is refused', async () => {
    const page = await opened(start, {
      [put]: () => problem(409, 'too_many', 'The list has more search sites than allowed.'),
    })
    await page.press('Add a site')
    await page.fill('One More', riffs.url)
    await page.submit()

    expect(page.wrapper.get(`${openDialog} [role="alert"]`).text()).toBe(
      'The list has more search sites than allowed.',
    )
    expect(page.wrapper.get<HTMLInputElement>('input[name="name"]').element.value).toBe('One More')
  })

  it('tells of a refusal that comes after the form was closed', async () => {
    let answer: (response: Response) => void = () => {}
    const page = await opened(start, {
      [put]: () => new Promise<Response>((resolve) => (answer = resolve)),
    })
    await page.press('Add a site')
    await page.fill('Odd', 'odd')
    await page.submit()
    await page.press('Cancel')
    answer(problem(500, 'internal'))
    await flushPromises()

    expect(page.messages()).toEqual([
      'error: Saving the search site failed. Something went wrong on the server. Try again.',
    ])
  })
})

describe('the order of the sites', () => {
  it.each([
    ['Move up: Wide Web', [tabs, web, riffs], 'Wide Web is now 2 of 3.'],
    ['Move down: Tab Shelf', [riffs, tabs, web], 'Tab Shelf is now 2 of 3.'],
    ['Move up: Riff Barn', [riffs, tabs, web], 'Riff Barn is now 1 of 3.'],
  ])('%s stores the list, says the place and keeps the focus', async (name, sites, said) => {
    const page = await opened()
    expect(page.wrapper.get('ol ~ [role="status"]').text()).toBe('')
    await page.press(name)

    expect(page.written).toEqual([sites])
    expect(page.listed()).toEqual(sites.map((site) => site.name))
    expect(page.wrapper.get('ol ~ [role="status"]').text()).toBe(said)
    expect(page.focused()).toBe(name)
  })

  it('moves the first no further up and the last no further down', async () => {
    const page = await opened()
    await page.press('Move up: Tab Shelf')
    await page.press('Move down: Wide Web')

    expect(page.written).toEqual([])
    expect(page.button('Move up: Tab Shelf').attributes('aria-disabled')).toBe('true')
    expect(page.button('Move down: Wide Web').attributes('aria-disabled')).toBe('true')
    expect(page.button('Move up: Wide Web').attributes('aria-disabled')).toBeUndefined()
  })

  it('stays as it was after a refusal, which is said at the site', async () => {
    const page = await opened(start, { [put]: () => problem(500, 'internal') })
    await page.press('Move up: Wide Web')

    expect(page.listed()).toEqual(['Tab Shelf', 'Riff Barn', 'Wide Web'])
    expect(page.wrapper.get('ol > li:nth-child(3) [role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(page.focused()).toBe('Move up: Wide Web')
  })
})

describe('taking sites away', () => {
  it('removes a site after asking', async () => {
    const page = await opened()
    await page.press('Remove Riff Barn')
    const question = page.wrapper.get('dialog[open][role="alertdialog"]')
    expect(question.get('h2').text()).toBe('Remove Riff Barn?')
    expect(page.written).toEqual([])

    await page.press('Remove site')

    expect(page.written).toEqual([[tabs, web]])
    expect(page.listed()).toEqual(['Tab Shelf', 'Wide Web'])
    expect(page.messages()).toEqual(['success: Riff Barn is removed.'])
    expect(document.activeElement).toBe(page.wrapper.get('h3').element)
  })

  it('stores an empty list when the last one goes', async () => {
    const page = await opened([tabs])
    await page.press('Remove Tab Shelf')
    await page.press('Remove site')

    expect(page.written).toEqual([[]])
    expect(page.wrapper.text()).toContain('No search site')
  })

  it('goes back to the list of the start after asking', async () => {
    const page = await opened([{ ...riffs, name: 'My Own' }])
    await page.press('Restore the original list')
    expect(page.wrapper.get('dialog[open][role="alertdialog"]').text()).toContain('are lost')
    expect(page.written).toEqual([])

    await page.press('Restore list')

    expect(page.written).toEqual([null])
    expect(page.listed()).toEqual(['Tab Shelf', 'Riff Barn', 'Wide Web'])
    expect(page.messages()).toEqual(['success: The original list is back.'])
    expect(page.focused()).toBe('Restore the original list')
  })

  it('keeps the list when going back is refused, and says why', async () => {
    const page = await opened([{ ...riffs, name: 'My Own' }], {
      [put]: () => problem(500, 'internal'),
    })
    await page.press('Restore the original list')
    await page.press('Restore list')

    expect(page.listed()).toEqual(['My Own'])
    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
  })
})
