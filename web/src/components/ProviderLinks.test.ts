import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import { createSession, sessionKey } from '../composables/useSession'
import { meResponse, stubApi } from '../testing/apiStub'
import ProviderLinks from './ProviderLinks.vue'
import { daisyClassesIn, setTwice } from '../testing/recipeClasses'
import { buttonVariants } from './ui/button'

const providers = [
  { slug: 'acme-id', display_name: 'Acme ID' },
  { slug: 'corp', display_name: 'Corp & Co' },
]

describe('provider links', () => {
  it('links each provider to the start of its flow with the intent, by navigation', () => {
    const wrapper = mount(ProviderLinks, {
      props: { providers, intent: 'signin', action: 'Sign in with' },
    })

    const links = wrapper.findAll('a')
    expect(links.map((link) => link.text())).toEqual([
      'Sign in with Acme ID',
      'Sign in with Corp & Co',
    ])
    expect(links.map((link) => link.attributes('href'))).toEqual([
      '/auth/oidc/acme-id/start?intent=signin',
      '/auth/oidc/corp/start?intent=signin',
    ])
    // The start is a browser navigation that redirects off-site; a form post would be blocked by the CSP.
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.find('button').exists()).toBe(false)
  })

  // The address of a start reaches the logs of proxies and the history of the browser, so an invite is named in it by
  // nothing: the server joins the invite whose token the browser got in a cookie when the page inspected the link.
  it('names no invite in the start of one', () => {
    const wrapper = mount(ProviderLinks, {
      props: { providers: [providers[0]], intent: 'invite', action: 'Join with' },
    })

    expect(wrapper.get('a').attributes('href')).toBe('/auth/oidc/acme-id/start?intent=invite')
  })

  // A link changes the account, and starts by a navigation, which carries no header: the user the page was loaded for
  // goes in the address instead (api/expectedUser.ts).
  it('names the user the page was loaded for in a link, and only there', async () => {
    const ada = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10'
    const { client } = stubApi({ 'GET /api/v1/me': () => meResponse({ id: ada }) })
    const session = createSession(client, () => undefined)
    await session.ensureLoaded()
    const global = { provide: { [sessionKey as symbol]: session } }

    const link = mount(ProviderLinks, {
      props: { providers: [providers[0]], intent: 'link', action: 'Link' },
      global,
    })
    const signIn = mount(ProviderLinks, {
      props: { providers: [providers[0]], intent: 'signin', action: 'Sign in with' },
      global,
    })

    expect(link.get('a').attributes('href')).toBe(
      `/auth/oidc/acme-id/start?intent=link&expected_user=${ada}`,
    )
    expect(signIn.get('a').attributes('href')).toBe('/auth/oidc/acme-id/start?intent=signin')
  })

  // The page that the browser comes back to says what was linked, so it has to know what was asked for.
  it('tells the page which provider is followed', async () => {
    const wrapper = mount(ProviderLinks, {
      props: { providers, intent: 'link', action: 'Link' },
    })
    wrapper.element.addEventListener('click', (event: Event) => event.preventDefault())

    await wrapper.findAll('a')[1]!.trigger('click')

    expect(wrapper.emitted('follow')).toEqual([['corp', expect.any(MouseEvent)]])
  })

  it('renders nothing without providers', () => {
    const wrapper = mount(ProviderLinks, {
      props: { providers: [], intent: 'signin', action: 'Sign in with' },
    })

    expect(wrapper.find('ul').exists()).toBe(false)
  })
})

describe('the look of the provider links', () => {
  it('draws each as an outline button over the whole width, which a long name wraps in', () => {
    const wrapper = mount(ProviderLinks, {
      props: { providers, intent: 'signin', action: 'Sign in with' },
    })

    for (const link of wrapper.findAll('a')) {
      expect(link.classes()).toEqual([
        ...buttonVariants({ variant: 'outline' }).split(' '),
        'w-full',
        'wrap-anywhere',
      ])
      expect(setTwice(link.attributes('class')!)).toEqual([])
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})
