import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, stubApi } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { linkClass } from '../../components/ui/link'
import { classesOf, each, expectNewLook } from '../../testing/newLook'

// The switch of password sign-in: what an administrator is told before turning it off, why it can be refused, and the
// way back (001/FR-033).

type Status = components['schemas']['PasswordSignInStatus']
type Responder = (request: Request) => Response | Promise<Response>

const statusRoute = 'GET /api/v1/admin/password-sign-in'
const setRoute = 'PUT /api/v1/admin/settings/auth.password_sign_in'
const command = 'tonesmith admin enable-password-sign-in'

async function opened(
  options: { status?: Partial<Status>; routes?: Record<string, Responder> } = {},
) {
  let status: Status = {
    enabled: true,
    refusal: null,
    users_without_identity: 3,
    ...options.status,
  }
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => meResponse(),
    [statusRoute]: () => Response.json(status),
    [setRoute]: async (request) => {
      const { value } = (await request.clone().json()) as { value: boolean }
      status = { ...status, enabled: value }

      return Response.json({ key: 'auth.password_sign_in', type: 'boolean', secret: false, value })
    },
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    ...options.routes,
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/admin/instance')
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
  const messages = () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`)

  return { wrapper, router, fetch, messages }
}

type Page = Awaited<ReturnType<typeof opened>>
type Wrapper = Page['wrapper']

const sent = (fetch: Page['fetch']) =>
  fetch.mock.calls.map(([r]) => r).filter((r) => r.method !== 'GET')

const find = (wrapper: Wrapper, label: string) =>
  wrapper.findAll('button').find((candidate) => candidate.text() === label)

async function press(scope: { findAll: Wrapper['findAll'] }, label: string) {
  const button = scope.findAll('button').find((candidate) => candidate.text() === label)
  if (!button) {
    throw new Error(`no button "${label}"`)
  }
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()
}

const question = (wrapper: Wrapper) => wrapper.get('dialog[open][role="alertdialog"]')
const asked = (wrapper: Wrapper) => wrapper.find('dialog[open]').exists()

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

describe('the instance settings page', () => {
  it('is listed for administrators and shows the switch with what turning it off means', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('nav').text()).toContain('Instance settings')
    expect(wrapper.get('h3').text()).toBe('Instance settings')
    expect(wrapper.findAll('h4').map((heading) => heading.text())).toEqual(['Password sign-in'])
    expect(wrapper.get('[data-state]').text()).toBe('Password sign-in is on.')
    expect(wrapper.text()).toContain('nobody can sign in with a password')
    expect(wrapper.get('[data-affected]').text()).toContain('3 active users')
    expect(wrapper.text()).toContain(command)
  })

  // The page has a control for each setting and no list of the others, so a new one needs a place here.
  it('leaves out no setting that the server declares, and names a command that exists', () => {
    const declared = [
      ...readFileSync(resolve('../internal/settings/registry.go'), 'utf8').matchAll(
        /^(?:const |\t)\w+Key = "([a-z_.]+)"/gm,
      ),
    ]
      .map(([, key]) => key!)
      .filter((key) => key !== 'auth.authenticator_key')
    expect(declared).toEqual(['auth.password_sign_in'])
    expect(readFileSync(resolve('../cmd/tonesmith/admin.go'), 'utf8')).toContain(
      'enable-password-sign-in',
    )
  })

  it('claims nothing about the switch while the answer is on its way', async () => {
    const { wrapper } = await opened({
      routes: { [statusRoute]: () => new Promise<Response>(() => {}) },
    })

    expect(wrapper.findComponent(LoadingMessage).props('text')).toBe(
      'Loading how password sign-in is set…',
    )
    expect(wrapper.text()).not.toContain('is on')
    expect(wrapper.text()).not.toContain('is off')
  })

  it('offers another try when the state cannot be loaded, and none to who is no administrator', async () => {
    let failing = true
    const { wrapper } = await opened({
      routes: {
        [statusRoute]: () =>
          failing
            ? problem(500, 'internal_error')
            : Response.json({ enabled: false, refusal: null, users_without_identity: 0 }),
      },
    })
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'The state of password sign-in could not be loaded.',
    )
    expect(wrapper.find('[data-state]').exists()).toBe(false)

    failing = false
    await press(wrapper, 'Try again')
    expect(wrapper.get('[data-state]').text()).toBe('Password sign-in is off.')

    const refused = await opened({
      routes: { [statusRoute]: () => problem(403, 'forbidden', 'For administrators only.') },
    })
    expect(refused.wrapper.get('[role="alert"]').text()).toBe('For administrators only.')
    expect(refused.wrapper.find('[data-action="retry"]').exists()).toBe(false)
  })

  it.each([
    ['no_enabled_provider', 'no identity provider is enabled', '/settings/admin/providers'],
    ['admin_identity_required', 'you could not sign in yourself', '/settings/identities'],
  ] as const)('says why it is refused (%s) and offers no button', async (refusal, why, way) => {
    const { wrapper } = await opened({ status: { refusal } })

    expect(wrapper.get('[data-refusal]').text()).toContain(why)
    expect(wrapper.find(`[data-refusal] a[href="${way}"]`).exists()).toBe(true)
    expect(find(wrapper, 'Turn off password sign-in')).toBeUndefined()
  })

  it('knows every refusal of the contract', () => {
    const contract = readFileSync(resolve('../api/openapi.yaml'), 'utf8')
    expect(contract).toContain('enum: [no_enabled_provider, admin_identity_required]')
  })

  it.each([
    [0, 'Every active user has a passkey or a linked identity at an enabled provider.'],
    [1, '1 active user has neither a passkey nor a linked identity at an enabled provider'],
    [7, '7 active users have neither a passkey nor a linked identity at an enabled provider'],
  ])('says how many would have no way in: %i', async (count, words) => {
    const { wrapper } = await opened({ status: { users_without_identity: count } })
    await press(wrapper, 'Turn off password sign-in')

    expect(question(wrapper).text()).toContain(words)
    expect(question(wrapper).text()).toContain(command)
  })

  it('asks with the count of that moment, safe by default, and changes nothing on a no', async () => {
    let count = 3
    const { wrapper, fetch } = await opened({
      routes: {
        [statusRoute]: () =>
          Response.json({ enabled: true, refusal: null, users_without_identity: count }),
      },
    })
    count = 4
    await press(wrapper, 'Turn off password sign-in')

    expect(question(wrapper).text()).toContain('Turn off password sign-in?')
    expect(question(wrapper).text()).toContain('4 active users')
    expect(document.activeElement?.textContent?.trim()).toBe('Cancel')
    await press(question(wrapper), 'Cancel')
    expect(sent(fetch)).toEqual([])
    expect(document.activeElement).toBe(find(wrapper, 'Turn off password sign-in')!.element)
  })

  it('asks no question when the state cannot be read anew', async () => {
    let failing = false
    const { wrapper } = await opened({
      routes: {
        [statusRoute]: () =>
          failing
            ? problem(500, 'internal_error')
            : Response.json({ enabled: true, refusal: null, users_without_identity: 1 }),
      },
    })
    failing = true
    await press(wrapper, 'Turn off password sign-in')

    expect(asked(wrapper)).toBe(false)
    expect(wrapper.text()).toContain('The state of password sign-in could not be loaded.')
  })

  it('turns it off after the question and on again without one', async () => {
    const { wrapper, fetch, messages } = await opened()
    await press(wrapper, 'Turn off password sign-in')
    await press(question(wrapper), 'Turn it off')

    expect(await sent(fetch)[0]!.json()).toEqual({ value: false })
    expect(wrapper.get('[data-state]').text()).toBe('Password sign-in is off.')
    expect(wrapper.text()).toContain(command)
    expect(document.activeElement).toBe(wrapper.get('h4').element)

    await press(wrapper, 'Turn on password sign-in')
    expect(asked(wrapper)).toBe(false)
    expect(await sent(fetch)[1]!.json()).toEqual({ value: true })
    expect(wrapper.get('[data-state]').text()).toBe('Password sign-in is on.')
    expect(messages()).toEqual([
      'success: Password sign-in is turned off.',
      'success: Password sign-in is turned on.',
    ])
  })

  it('shows a refusal of the server in its words, with the state read anew', async () => {
    let refused = false
    const detail = 'Enable an identity provider first.'
    const { wrapper } = await opened({
      routes: {
        [statusRoute]: () =>
          Response.json({
            enabled: true,
            refusal: refused ? 'no_enabled_provider' : null,
            users_without_identity: 0,
          }),
        [setRoute]: () => {
          refused = true

          return problem(409, 'no_enabled_provider', detail)
        },
      },
    })
    await press(wrapper, 'Turn off password sign-in')
    await press(question(wrapper), 'Turn it off')

    expect(wrapper.get('[role="alert"]').text()).toBe(detail)
    expect(wrapper.find('[data-refusal]').exists()).toBe(true)
    expect(document.activeElement).toBe(wrapper.get('h4').element)
  })

  it('leads through a recent sign-in when the last one is too old', async () => {
    const { wrapper } = await opened({
      routes: { [setRoute]: () => problem(403, 'reconfirmation_required') },
    })
    await press(wrapper, 'Turn off password sign-in')
    await press(question(wrapper), 'Turn it off')

    expect(wrapper.get('[role="alert"]').text()).toContain(
      'Changing password sign-in needs a recent sign-in',
    )
  })

  it('says a refusal in a toast when the page was left meanwhile', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, router, messages } = await opened({
      routes: {
        [setRoute]: () => new Promise<Response>((done) => (answer = done)),
      },
    })
    await press(wrapper, 'Turn off password sign-in')
    await press(question(wrapper), 'Turn it off')
    await router.push('/settings/account')
    await flushPromises()
    answer(problem(500, 'internal_error'))
    await flushPromises()

    expect(messages()).toEqual([
      'error: Turning password sign-in off failed. Something went wrong on the server. Try again.',
    ])
  })
})

describe('the instance settings page, its look', () => {
  it('takes it from the recipes, with the switch and a refusal', async () => {
    const { wrapper } = await opened({
      routes: { [setRoute]: () => problem(500, 'internal_error') },
    })
    await press(wrapper, 'Turn off password sign-in')
    await press(question(wrapper), 'Turn it off')

    expect(classesOf(wrapper.get('h3'))).toBe('title-section')
    expect(classesOf(wrapper.get('h4'))).toBe('title-sub')
    expect(classesOf(wrapper.get('[role="alert"]'))).toBe(alertVariants({ variant: 'destructive' }))
    expect(classesOf(find(wrapper, 'Turn off password sign-in')!)).toBe(
      buttonVariants({ variant: 'outline' }),
    )
    expectNewLook(wrapper)
  })

  it('takes it from the recipes to turn it on again', async () => {
    const { wrapper } = await opened({ status: { enabled: false } })

    expect(classesOf(find(wrapper, 'Turn on password sign-in')!)).toBe(buttonVariants())
    expectNewLook(wrapper)
  })

  it.each(['no_enabled_provider', 'admin_identity_required'] as const)(
    'takes it from the recipes on the ways out of %s',
    async (refusal) => {
      const { wrapper } = await opened({ status: { refusal } })

      for (const classes of each(wrapper, '[data-refusal] a')) {
        expect(classes).toBe(linkClass)
      }
      expectNewLook(wrapper)
    },
  )
})
