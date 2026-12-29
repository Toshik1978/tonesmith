import { Music } from '@lucide/vue'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createTheme, themeKey } from '../composables/useTheme'
import { createToasts, toastsKey } from '../composables/useToasts'
import { meResponse, problem, stubApi, versionResponse } from '../testing/apiStub'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { memoryStorage } from '../testing/memoryStorage'
import { daisyClassesIn, setTwice } from '../testing/recipeClasses'
import { shellRouter } from '../testing/shellRouter'
import TopBar from './TopBar.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

type Options = {
  version?: () => Response
  signedIn?: boolean
  signOut?: () => Response | Promise<Response>
  isAdmin?: boolean
  canSignInAgain?: boolean
  external?: boolean
  router?: Router
}

// topBar mounts the top bar on the start page. version and signOut are the answers to those requests; signedIn says
// whether the server knows a user to begin with, and server.signedIn whether it still does.
async function topBar(options: Options = {}) {
  // userId is whom the server answers with, when it is not the user the bar was mounted for.
  const server: { signedIn: boolean; userId?: string } = { signedIn: options.signedIn ?? false }
  const { client, fetch } = stubApi({
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/me/identities': () => Response.json([]),
    'GET /api/v1/me': () =>
      server.signedIn
        ? meResponse({
            is_admin: options.isAdmin ?? true,
            can_sign_in_again: options.canSignInAgain ?? true,
            has_password: options.canSignInAgain ?? true,
            external_auth: options.external ?? false,
            ...(server.userId ? { id: server.userId } : {}),
          })
        : problem(401, 'unauthenticated'),
    'GET /api/v1/version': options.version ?? versionResponse,
    'POST /api/v1/auth/sign-out': options.signOut ?? (() => new Response(null, { status: 204 })),
  })
  const otherUser = vi.fn()
  const session = createSession(client, otherUser)
  await session.ensureLoaded()
  const toasts = createToasts()
  const router = options.router ?? shellRouter()
  await router.push('/')

  const wrapper = mount(TopBar, {
    attachTo: document.body,
    global: {
      plugins: [router],
      provide: {
        [apiKey as symbol]: client,
        [sessionKey as symbol]: session,
        [toastsKey as symbol]: toasts,
        [themeKey as symbol]: createTheme(() => memoryStorage(), document.createElement('html')),
      },
    },
  })
  await flushPromises()
  const messages = () => toasts.items.value.map(({ message }) => message)

  return { wrapper, router, fetch, server, session, messages, otherUser }
}

// opened mounts the top bar and opens its menu.
async function opened(version?: () => Response) {
  const { wrapper, router } = await topBar({ version })
  await menuButton(wrapper).trigger('click')

  return { wrapper, router }
}

const menuButton = (wrapper: VueWrapper) => wrapper.get('button')
const isOpen = (wrapper: VueWrapper) => wrapper.find('[data-menu]').exists()

describe('top bar', () => {
  it('has the sections between the product name and the account menu', async () => {
    const section = { label: 'Songs', icon: Music }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/', name: 'songs', component: { render: () => null }, meta: { section } }],
    })
    const { wrapper } = await topBar({ signedIn: true, router })

    const nav = wrapper.get('nav[aria-label="Main"]').element
    expect(wrapper.get('h1').element.compareDocumentPosition(nav)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
    expect(nav.compareDocumentPosition(menuButton(wrapper).element)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
  })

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

describe('account menu', () => {
  const signOutButton = (wrapper: VueWrapper) =>
    wrapper.findAll('[data-menu] button').find((button) => button.text() === 'Sign out')

  // signedIn mounts the top bar for a signed-in user and opens the menu.
  async function signedIn(options: Options = {}) {
    const bar = await topBar({ ...options, signedIn: true })
    await menuButton(bar.wrapper).trigger('click')

    return bar
  }

  async function signOut(wrapper: VueWrapper) {
    ;(signOutButton(wrapper)!.element as HTMLButtonElement).focus()
    await signOutButton(wrapper)!.trigger('click')
    await flushPromises()
  }

  it('has the look of the design system, without a class of DaisyUI or a shadow', async () => {
    const { wrapper } = await signedIn({ signOut: () => problem(500, 'internal_error') })
    await signOut(wrapper)

    const button = (variant: 'ghost' | 'outline') => buttonVariants({ variant }).split(' ')
    const settings = wrapper.findAll('[data-menu] a').find((link) => link.text() === 'Settings')!
    expect(menuButton(wrapper).classes()).toEqual(expect.arrayContaining(button('ghost')))
    expect(menuButton(wrapper).classes()).toEqual(expect.arrayContaining(['max-w-full', 'min-w-0']))
    expect(settings.classes()).toEqual(button('outline'))
    expect(signOutButton(wrapper)!.classes()).toEqual(button('outline'))
    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(wrapper.get('header').classes()).toEqual(['border-b', 'border-border', 'bg-background'])
    expect(wrapper.get('h1').classes()).toEqual(
      expect.arrayContaining(['text-lg', 'font-extrabold', 'tracking-[-0.02em]']),
    )
    expect(wrapper.get('h1 a').classes()).toContain('focus-visible:outline-ring')
    expect(wrapper.get('[data-menu]').classes()).toEqual(
      expect.arrayContaining(['rounded-lg', 'border', 'border-border', 'bg-background']),
    )
    const [name, email, version] = wrapper.findAll('[data-menu] p:not([role])')
    expect(name!.classes()).toContain('font-semibold')
    for (const secondary of [email!, version!]) {
      expect(secondary.classes()).toEqual(
        expect.arrayContaining(['text-sm', 'text-muted-foreground']),
      )
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
    for (const element of wrapper.element.querySelectorAll('[class]')) {
      expect(setTwice(element.getAttribute('class')!)).toEqual([])
      expect(element.getAttribute('class')).not.toContain('shadow')
    }
  })

  it('has a button named after the user', async () => {
    const { wrapper } = await topBar({ signedIn: true })

    const button = menuButton(wrapper)
    expect(button.text()).toBe('Ada Admin')
    expect(button.attributes('aria-label')).toBe('Account: Ada Admin')
    // The whole name is there for the pointer when it is cut, and is not read a second time.
    expect(button.get('span').attributes('title')).toBe('Ada Admin')
    expect(button.attributes('title')).toBeUndefined()
    expect(button.attributes('aria-expanded')).toBe('false')
    expect(isOpen(wrapper)).toBe(false)
  })

  it('shows whose account it is, the theme, sign-out and the version', async () => {
    const { wrapper } = await signedIn()

    const menu = wrapper.get(`#${menuButton(wrapper).attributes('aria-controls')}`)
    expect(menu.text()).toContain('Ada Admin')
    expect(menu.text()).toContain('admin@example.com')
    expect(menu.get('fieldset legend').text()).toBe('Theme')
    expect(menu.text()).toContain('Version 1.2.3')
    expect(signOutButton(wrapper)?.attributes('type')).toBe('button')
  })

  const settingsLink = (wrapper: VueWrapper) =>
    wrapper.findAll('[data-menu] a').find((link) => link.text() === 'Settings')

  it.each([true, false])(
    'leads to the settings (administrator: %s), and gives the focus back to its button',
    async (isAdmin) => {
      const { wrapper, router } = await signedIn({ isAdmin })
      const link = settingsLink(wrapper)!
      expect(link.attributes('href')).toBe('/settings')
      ;(link.element as HTMLElement).focus()

      await link.trigger('click', { button: 0 })
      await flushPromises()

      expect(router.currentRoute.value.path).toBe('/settings')
      expect(isOpen(wrapper)).toBe(false)
      expect(document.activeElement).toBe(menuButton(wrapper).element)
    },
  )

  it('offers no settings to a visitor', async () => {
    const visitor = await opened()
    expect(settingsLink(visitor.wrapper)).toBeUndefined()
  })

  it('names nobody and offers no sign-out to a visitor who is signed out', async () => {
    const { wrapper } = await opened()

    expect(menuButton(wrapper).attributes('aria-label')).toBeUndefined()
    expect(signOutButton(wrapper)).toBeUndefined()
  })

  const signOuts = (fetch: Awaited<ReturnType<typeof topBar>>['fetch']) =>
    fetch.mock.calls.filter(([request]) => request.method === 'POST')

  it('warns whoever could not sign in again, and signs out only if they confirm', async () => {
    const { wrapper, fetch, router } = await signedIn({ canSignInAgain: false })
    const question = () => wrapper.get('dialog[role="alertdialog"]')

    await signOut(wrapper)

    expect(signOuts(fetch)).toHaveLength(0)
    expect(question().get('h2').text()).toBe('Sign out?')
    expect(question().text()).toContain('you could not sign in again now: you have no password')
    expect(question().text()).toContain('ask an administrator for a password reset link')
    await question().get('[data-action="cancel"]').trigger('click')
    await flushPromises()
    expect(signOuts(fetch)).toHaveLength(0)
    expect(document.activeElement).toBe(menuButton(wrapper).element)

    await menuButton(wrapper).trigger('click')
    await signOut(wrapper)
    await question().get('[data-action="confirm"]').trigger('click')
    await flushPromises()

    expect(signOuts(fetch)).toHaveLength(1)
    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
  })

  it('signs out and goes to the sign-in page, with the focus on the menu button', async () => {
    const { wrapper, router, fetch, messages } = await signedIn()

    await signOut(wrapper)

    expect(fetch.mock.calls.map(([request]) => new URL(request.url).pathname)).toContain(
      '/api/v1/auth/sign-out',
    )
    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
    expect(isOpen(wrapper)).toBe(false)
    expect(menuButton(wrapper).text()).toBe('Menu')
    expect(document.activeElement).toBe(menuButton(wrapper).element)
    expect(messages()).toEqual([])
  })

  it('says so, stays and keeps the user when signing out fails', async () => {
    const { wrapper, router, session, messages } = await signedIn({
      signOut: () => problem(500, 'internal_error'),
    })

    await signOut(wrapper)

    expect(wrapper.get('[data-menu] [role="alert"]').text()).toBe('Signing out failed. Try again.')
    expect(router.currentRoute.value.path).toBe('/')
    expect(session.isSignedIn.value).toBe(true)
    expect(document.activeElement).toBe(signOutButton(wrapper)!.element)
    expect(messages()).toEqual([])

    // The menu that is opened again starts clean.
    await menuButton(wrapper).trigger('click')
    await menuButton(wrapper).trigger('click')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('says in a toast that signing out failed when the menu was closed meanwhile', async () => {
    let answer!: (response: Response) => void
    const { wrapper, messages } = await signedIn({
      signOut: () => new Promise<Response>((resolve) => (answer = resolve)),
    })
    await signOut(wrapper)
    await menuButton(wrapper).trigger('click')

    answer(problem(500, 'internal_error'))
    await flushPromises()

    expect(messages()).toEqual(['Signing out failed. Try again.'])
  })

  it('sends one request however often Sign out is pressed while it runs', async () => {
    let answer!: (response: Response) => void
    const { wrapper, fetch } = await signedIn({
      signOut: () => new Promise<Response>((resolve) => (answer = resolve)),
    })

    await signOut(wrapper)
    await signOut(wrapper)

    expect(signOutButton(wrapper)!.attributes('aria-disabled')).toBe('true')
    expect(fetch.mock.calls.filter(([request]) => request.method === 'POST')).toHaveLength(1)
    answer(new Response(null, { status: 204 }))
    await flushPromises()
  })

  it('says that the session had ended when it had, and leads back after a sign-in', async () => {
    // As after signing out in another tab.
    const { wrapper, router, server, messages } = await signedIn({
      signOut: () => problem(401, 'unauthenticated'),
    })
    await router.push('/other')
    await menuButton(wrapper).trigger('click')
    server.signedIn = false

    await signOut(wrapper)

    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/other')
    expect(messages()).toEqual(['Your session has ended. Sign in again.'])
    expect(menuButton(wrapper).text()).toBe('Menu')
    expect(document.activeElement).toBe(menuButton(wrapper).element)
  })

  // In both cases another tab signed in between the refusal and the question who is signed in.
  it('loads the page anew, and does not go on, when another user is signed in by then', async () => {
    const { wrapper, server, otherUser, messages } = await signedIn({
      signOut: () => problem(401, 'unauthenticated'),
    })
    server.userId = '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa'

    await signOut(wrapper)

    expect(otherUser).toHaveBeenCalledOnce()
    expect(messages()).toEqual([])
  })

  it('says that signing out failed when the same user is signed in again by then', async () => {
    const { wrapper, router, otherUser, messages } = await signedIn({
      signOut: () => problem(401, 'unauthenticated'),
    })

    await signOut(wrapper)

    expect(wrapper.get('[data-menu] [role="alert"]').text()).toBe('Signing out failed. Try again.')
    expect(document.activeElement).toBe(signOutButton(wrapper)!.element)
    expect(router.currentRoute.value.path).toBe('/')
    expect(otherUser).not.toHaveBeenCalled()
    expect(messages()).toEqual([])
  })
})

describe('the top bar behind a login in front of the service', () => {
  it('offers no sign-out', async () => {
    const { wrapper } = await topBar({ signedIn: true, external: true })
    await wrapper.get('header button').trigger('click')

    const menu = wrapper.get('[data-menu]')
    expect(menu.text()).toContain('admin@example.com')
    expect(menu.text()).toContain('Settings')
    expect(menu.text()).not.toContain('Sign out')
  })
})
