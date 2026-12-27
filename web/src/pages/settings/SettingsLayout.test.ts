import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import { createSession, sessionKey } from '../../composables/useSession'
import { createAppRouter } from '../../router'
import { meResponse, stubApi } from '../../testing/apiStub'

// settingsAt mounts the application's routes at path for an administrator or a plain user. The layout is the
// route's component, so the test renders the router's own view.
async function settingsAt(path: string, isAdmin: boolean) {
  const { client } = stubApi({
    'GET /api/v1/me': () => meResponse({ is_admin: isAdmin }),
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
  it.each(['/settings', '/settings/admin', '/settings/admin/users'])(
    'opens %s as the users, for an administrator',
    async (path) => {
      const { wrapper, router } = await settingsAt(path, true)

      expect(router.currentRoute.value.fullPath).toBe('/settings/admin/users')
      expect(wrapper.get('h2').text()).toBe('Settings')
      expect(wrapper.get('h3').text()).toBe('Users')
    },
  )

  it('lists the sections there are, and marks the one the user is on', async () => {
    const { wrapper } = await settingsAt('/settings', true)

    const links = wrapper.findAll('nav[aria-label="Settings sections"] a')
    expect(links.map((link) => `${link.text()} -> ${link.attributes('href')}`)).toEqual([
      'Users -> /settings/admin/users',
    ])
    expect(links[0]!.attributes('aria-current')).toBe('page')
  })

  it.each(['/settings', '/settings/admin', '/settings/admin/users'])(
    'refuses %s to a user who is not an administrator',
    async (path) => {
      const { wrapper, router } = await settingsAt(path, false)

      expect(router.currentRoute.value.name).toBe('home')
      expect(wrapper.find('nav[aria-label="Settings sections"]').exists()).toBe(false)
    },
  )
})
