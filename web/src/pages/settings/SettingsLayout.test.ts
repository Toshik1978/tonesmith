import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import { createSession, sessionKey } from '../../composables/useSession'
import { createAppRouter } from '../../router'
import { meResponse, stubApi } from '../../testing/apiStub'
import { setTwice } from '../../testing/recipeClasses'

// settingsAt mounts the application's routes at path for an administrator or a plain user. The layout is the
// route's component, so the test renders the router's own view.
async function settingsAt(path: string, isAdmin: boolean, external = false) {
  const { client } = stubApi({
    'GET /api/v1/me': () => meResponse({ is_admin: isAdmin, external_auth: external }),
    'GET /api/v1/admin/users': () => Response.json({ users: [], invites: [] }),
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push(path)
  const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
    global: {
      plugins: [router],
      provide: { [sessionKey as symbol]: session, [apiKey as symbol]: client },
    },
  })
  await flushPromises()

  return { wrapper, router }
}

describe('settings layout', () => {
  it.each(['/settings/admin', '/settings/admin/users'])(
    'opens %s as the users, for an administrator',
    async (path) => {
      const { wrapper, router } = await settingsAt(path, true)

      expect(router.currentRoute.value.fullPath).toBe('/settings/admin/users')
      expect(wrapper.get('h2').text()).toBe('Settings')
      expect(wrapper.get('h3').text()).toBe('Users')
    },
  )

  it.each([true, false])(
    'opens /settings as the account page (administrator: %s)',
    async (isAdmin) => {
      const { wrapper, router } = await settingsAt('/settings', isAdmin)

      expect(router.currentRoute.value.fullPath).toBe('/settings/account')
      expect(wrapper.get('h3').text()).toBe('Account')
    },
  )

  const links = (wrapper: Awaited<ReturnType<typeof settingsAt>>['wrapper']) =>
    wrapper.findAll('nav[aria-label="Settings sections"] a')
  const listed = (wrapper: Awaited<ReturnType<typeof settingsAt>>['wrapper']) =>
    links(wrapper).map((link) => `${link.text()} -> ${link.attributes('href')}`)

  it('lists the sections for an administrator, and marks the one they are on', async () => {
    const { wrapper } = await settingsAt('/settings', true)

    expect(listed(wrapper)).toEqual([
      'Account -> /settings/account',
      'Security -> /settings/security',
      'Linked identities -> /settings/identities',
      'Sessions -> /settings/sessions',
      'Search sites -> /settings/search-sites',
      'Users -> /settings/admin/users',
      'Identity providers -> /settings/admin/providers',
      'Instance settings -> /settings/admin/instance',
      'Libraries -> /settings/admin/libraries',
      'Security events -> /settings/admin/security-events',
    ])
    expect(links(wrapper)[0]!.attributes('aria-current')).toBe('page')
  })

  it('lists no section of an administrator to anybody else', async () => {
    const { wrapper } = await settingsAt('/settings', false)

    expect(listed(wrapper)).toEqual([
      'Account -> /settings/account',
      'Security -> /settings/security',
      'Linked identities -> /settings/identities',
      'Sessions -> /settings/sessions',
      'Search sites -> /settings/search-sites',
    ])
  })

  it.each(['/settings/admin', '/settings/admin/users'])(
    'refuses %s to a user who is not an administrator',
    async (path) => {
      const { wrapper, router } = await settingsAt(path, false)

      expect(router.currentRoute.value.name).toBe('home')
      expect(wrapper.find('nav[aria-label="Settings sections"]').exists()).toBe(false)
    },
  )
})

describe('settings layout behind a login in front of the service', () => {
  it('lists no section of the built-in login', async () => {
    const { wrapper } = await settingsAt('/settings', true, true)

    const labels = wrapper.findAll('nav[aria-label="Settings sections"] a').map((a) => a.text())
    expect(labels).toEqual(['Account', 'Search sites', 'Users', 'Libraries', 'Security events'])
  })
})

describe('the look of the settings frame', () => {
  // With the colour, what marks the current section without it.
  const mark = [
    'bg-accent',
    'text-accent-foreground',
    'font-semibold',
    'underline',
    'decoration-2',
    'underline-offset-4',
  ]

  it('draws the title and the links of its navigation', async () => {
    const { wrapper } = await settingsAt('/settings', true)
    const nav = wrapper.get('nav')

    expect(wrapper.get('h2').classes()).toEqual(['title-page'])
    for (const link of nav.findAll('a')) {
      expect(link.classes()).toEqual(
        expect.arrayContaining([
          'min-h-11',
          'rounded-md',
          'focus-visible:outline-ring',
          // Only while it is not the current one, whose ground stays under the pointer.
          'not-aria-[current=page]:hover:bg-muted',
        ]),
      )
      expect(setTwice(link.classes().join(' '))).toEqual([])
    }
  })

  it('marks the current section by more than colour, and no other', async () => {
    const { wrapper, router } = await settingsAt('/settings', false)

    for (const path of ['/settings/account', '/settings/sessions']) {
      await router.push(path)
      await flushPromises()

      const current = wrapper.findAll('nav a[aria-current="page"]')
      expect(current.map((link) => link.attributes('href'))).toEqual([path])
      expect(current[0]!.classes()).toEqual(expect.arrayContaining(mark))
      for (const other of wrapper.findAll('nav a:not([aria-current])')) {
        expect(other.classes().filter((name) => mark.includes(name))).toEqual([])
      }
    }
  })
})
