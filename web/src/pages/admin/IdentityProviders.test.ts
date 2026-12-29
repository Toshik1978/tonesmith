import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, problemWithFields, stubApi } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { checkboxClass, inputClass } from '../../components/ui/field'
import { linkClass } from '../../components/ui/link'
import { classesOf, each, expectNewLook } from '../../testing/newLook'

// What an administrator does to identity providers: add, change, disable, enable and delete them, with a question
// before what takes a way to sign in away, and the client secret never shown (001/FR-026).

type Provider = components['schemas']['Provider']
type ProviderWrite = components['schemas']['ProviderWrite']
type Responder = (request: Request) => Response | Promise<Response>

const origin = window.location.origin
const secret = 'made-up client secret'

const acme: Provider = {
  id: '11111111-1111-4111-8111-111111111111',
  slug: 'acme-id',
  display_name: 'Acme ID',
  issuer: 'https://id.example.com',
  client_id: 'tonesmith',
  scopes: ['openid', 'email', 'profile'],
  enabled: true,
  client_secret_set: true,
  redirect_uri: 'https://tones.example.com/auth/oidc/acme-id/callback',
}
const corp: Provider = {
  id: '22222222-2222-4222-8222-222222222222',
  slug: 'corp',
  display_name: 'Corp',
  issuer: 'https://sso.example.org',
  client_id: 'corp-client',
  scopes: ['openid'],
  enabled: false,
  client_secret_set: false,
  redirect_uri: 'https://tones.example.com/auth/oidc/corp/callback',
}

const noContent = () => new Response(null, { status: 204 })

async function opened(
  options: { providers?: Provider[]; routes?: Record<string, Responder> } = {},
) {
  let providers = options.providers ?? [acme, corp]
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => meResponse(),
    'GET /api/v1/admin/identity-providers': () => Response.json(providers),
    'POST /api/v1/admin/identity-providers': async (request) => {
      const body = (await request.clone().json()) as ProviderWrite
      const added = { ...acme, ...body, id: '33333333-3333-4333-8333-333333333333' } as Provider
      providers = [...providers, added]

      return Response.json(added, { status: 201 })
    },
    ...Object.fromEntries(
      providers.flatMap(({ id }): [string, Responder][] => [
        [
          `PUT /api/v1/admin/identity-providers/${id}`,
          async (request) => {
            const body = (await request.clone().json()) as ProviderWrite
            providers = providers.map((item) => (item.id === id ? { ...item, ...body } : item))

            return Response.json(providers.find((item) => item.id === id))
          },
        ],
        [
          `DELETE /api/v1/admin/identity-providers/${id}`,
          () => {
            providers = providers.filter((item) => item.id !== id)

            return noContent()
          },
        ],
      ]),
    ),
    'GET /api/v1/me/identities': () => Response.json([]),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    ...options.routes,
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/admin/providers')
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

const card = (wrapper: Wrapper, name: string) =>
  wrapper.findAll('li').find((item) => item.find('h4').exists() && item.get('h4').text() === name)!

const dialog = (wrapper: Wrapper) => wrapper.get('dialog[open]:not([role="alertdialog"])')
const dialogOpen = (wrapper: Wrapper) =>
  wrapper.find('dialog[open]:not([role="alertdialog"])').exists()
const question = (wrapper: Wrapper) => wrapper.get('dialog[open][role="alertdialog"]')

async function press(scope: { findAll: Wrapper['findAll'] }, label: string) {
  const button = scope.findAll('button').find((candidate) => candidate.text() === label)
  if (!button) {
    throw new Error(`no button "${label}"`)
  }
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()
}

const field = (wrapper: Wrapper, name: string) =>
  dialog(wrapper).get<HTMLInputElement>(`input[name="${name}"]`)

async function fill(wrapper: Wrapper, values: Record<string, string>) {
  for (const [name, value] of Object.entries(values)) {
    await field(wrapper, name).setValue(value)
  }
}

async function save(wrapper: Wrapper) {
  // As a press of the button does, the focus is in the form when it is sent.
  dialog(wrapper).get<HTMLButtonElement>('button[type="submit"]').element.focus()
  await dialog(wrapper).get('form').trigger('submit')
  await flushPromises()
}

const address = (scope: ReturnType<typeof card> | ReturnType<typeof dialog>) =>
  scope.find<HTMLInputElement>('input[name="redirect_uri"]')

const newProvider = {
  display_name: 'Example ID',
  slug: 'example-id',
  issuer: 'https://login.example.com',
  client_id: 'tonesmith',
}

const writeText = vi.fn<(text: string) => Promise<void>>()

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
})

describe('the identity providers page', () => {
  it('is listed for administrators and shows each provider, its secret only as set or not', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('nav').text()).toContain('Identity providers')
    expect(wrapper.get('h3').text()).toBe('Identity providers')
    const first = card(wrapper, 'Acme ID')
    expect(first.text()).toContain('https://id.example.com')
    expect(first.text()).toContain('Enabled')
    expect(first.get('[data-secret]').text()).toBe('Set')
    expect(address(first).element.value).toBe(acme.redirect_uri)
    expect(card(wrapper, 'Corp').get('[data-secret]').text()).toBe('Not set')
  })

  it('copies the address to register, and says so', async () => {
    const { wrapper } = await opened()
    const first = card(wrapper, 'Acme ID')

    await press(first, 'Copy address')

    expect(writeText).toHaveBeenCalledWith(acme.redirect_uri)
    expect(first.get('[data-copy-status]').text()).toBe('Copied.')
  })

  it('says to copy by hand when the clipboard refuses', async () => {
    const { wrapper } = await opened()
    writeText.mockRejectedValue(new Error('denied'))

    await press(card(wrapper, 'Acme ID'), 'Copy address')

    expect(card(wrapper, 'Acme ID').get('[data-copy-status]').text()).toContain('from the field')
  })

  it('says that it loads, and claims no empty list, until the answer is there', async () => {
    const { wrapper } = await opened({
      routes: { 'GET /api/v1/admin/identity-providers': () => new Promise<Response>(() => {}) },
    })

    expect(wrapper.findComponent(LoadingMessage).props('text')).toBe(
      'Loading the identity providers…',
    )
    expect(wrapper.text()).not.toContain('No identity provider yet')
  })

  it('says so when there is none', async () => {
    const { wrapper } = await opened({ providers: [] })

    expect(wrapper.text()).toContain('No identity provider yet')
  })

  it('offers another try when they cannot be loaded, and none to who is no administrator', async () => {
    let failing = true
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/identity-providers': () =>
          failing ? problem(500, 'internal_error') : Response.json([acme]),
      },
    })
    expect(wrapper.get('[role="alert"]').text()).toBe('The identity providers could not be loaded.')

    failing = false
    await press(wrapper, 'Try again')
    expect(card(wrapper, 'Acme ID').exists()).toBe(true)

    const refused = await opened({
      routes: {
        'GET /api/v1/admin/identity-providers': () =>
          problem(403, 'forbidden', 'For administrators only.'),
      },
    })
    expect(refused.wrapper.get('[role="alert"]').text()).toBe('For administrators only.')
    expect(refused.wrapper.find('[data-action="retry"]').exists()).toBe(false)
  })

  it('leads to sign in when the session has ended', async () => {
    let calls = 0
    const { router } = await opened({
      routes: {
        'GET /api/v1/me': () => (calls++ === 0 ? meResponse() : problem(401, 'unauthenticated')),
        'GET /api/v1/admin/identity-providers': () => problem(401, 'unauthenticated'),
      },
    })

    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/settings/admin/providers')
  })
})

describe('the identity providers page, adding', () => {
  it('shows the address to register while the slug is typed, with a way to copy it', async () => {
    const { wrapper } = await opened({ providers: [] })
    await press(wrapper, 'Add identity provider')
    expect(address(dialog(wrapper)).exists()).toBe(false)

    await fill(wrapper, { slug: 'corp' })

    expect(address(dialog(wrapper)).element.value).toBe(`${origin}/auth/oidc/corp/callback`)
    await press(dialog(wrapper), 'Copy address')
    expect(writeText).toHaveBeenCalledWith(`${origin}/auth/oidc/corp/callback`)

    await fill(wrapper, { slug: 'Not a slug' })
    expect(address(dialog(wrapper)).exists()).toBe(false)
  })

  it('takes the public address from a provider that the server has named one for', async () => {
    const { wrapper } = await opened()
    await press(wrapper, 'Add identity provider')

    await fill(wrapper, { slug: 'example-id' })

    expect(address(dialog(wrapper)).element.value).toBe(
      'https://tones.example.com/auth/oidc/example-id/callback',
    )
  })

  it('forms the address and accepts slugs as the server does', () => {
    const source = readFileSync(resolve('../internal/oidc/providers.go'), 'utf8')
    expect(source).toContain('p.publicURL + "/auth/oidc/" + slug + "/callback"')
    const contract = readFileSync(resolve('../api/openapi.yaml'), 'utf8')
    expect(contract).toContain('slug: { type: string, pattern: "^[a-z0-9-]{1,40}$" }')
    // The scopes that the form starts with are those that the server takes when none are given.
    expect(source).toContain('[]string{scopeOpenID, "email", "profile"}')
  })

  it('adds a provider, and keeps the secret nowhere', async () => {
    const { wrapper, fetch, messages } = await opened({ providers: [] })
    await press(wrapper, 'Add identity provider')
    expect(field(wrapper, 'scopes').element.value).toBe('openid email profile')
    expect(field(wrapper, 'client_secret').element.type).toBe('password')

    await fill(wrapper, { ...newProvider, client_secret: secret })
    await save(wrapper)

    expect(await sent(fetch)[0]!.json()).toEqual({
      ...newProvider,
      client_secret: secret,
      scopes: ['openid', 'email', 'profile'],
      enabled: true,
    })
    expect(dialogOpen(wrapper)).toBe(false)
    expect(messages()).toEqual([
      'success: Example ID is added. Register its redirect address at the provider.',
    ])
    expect(card(wrapper, 'Example ID').exists()).toBe(true)
    await press(wrapper, 'Add identity provider')
    expect(field(wrapper, 'client_secret').element.value).toBe('')
    expect(document.body.innerHTML).not.toContain(secret)
  })

  it('puts the refusals at their fields, focuses the first, and empties the secret', async () => {
    const { wrapper } = await opened({
      providers: [],
      routes: {
        'POST /api/v1/admin/identity-providers': () =>
          problemWithFields(
            [
              { field: 'issuer', message: 'Use the HTTPS issuer URL.' },
              { field: 'scopes', message: 'Include openid.' },
            ],
            422,
            'invalid_provider',
          ),
      },
    })
    await press(wrapper, 'Add identity provider')
    await fill(wrapper, { ...newProvider, client_secret: secret })
    await save(wrapper)

    for (const [name, message] of [
      ['issuer', 'Use the HTTPS issuer URL.'],
      ['scopes', 'Include openid.'],
    ] as const) {
      const input = field(wrapper, name)
      expect(input.attributes('aria-invalid')).toBe('true')
      const [error] = input.attributes('aria-describedby')!.split(' ')
      expect(dialog(wrapper).get(`[id="${error}"]`).text()).toBe(message)
    }
    expect(document.activeElement).toBe(field(wrapper, 'issuer').element)
    expect(field(wrapper, 'client_secret').element.value).toBe('')
    expect(dialog(wrapper).text()).toContain('Type the client secret again')
  })

  it('says at the slug that another provider has it', async () => {
    const { wrapper } = await opened({
      routes: {
        'POST /api/v1/admin/identity-providers': () =>
          problem(409, 'slug_taken', 'Another identity provider has this slug.'),
      },
    })
    await press(wrapper, 'Add identity provider')
    await fill(wrapper, newProvider)
    await save(wrapper)

    expect(field(wrapper, 'slug').attributes('aria-invalid')).toBe('true')
    expect(dialog(wrapper).text()).toContain('Another identity provider has this slug.')
    expect(document.activeElement).toBe(field(wrapper, 'slug').element)
  })

  it('says a refusal that names no field at the top of the form', async () => {
    const { wrapper } = await opened({
      routes: { 'POST /api/v1/admin/identity-providers': () => problem(500, 'internal_error') },
    })
    await press(wrapper, 'Add identity provider')
    await save(wrapper)

    expect(dialog(wrapper).get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
  })

  it('leads through a recent sign-in when the last one is too old', async () => {
    const { wrapper } = await opened({
      routes: {
        'POST /api/v1/admin/identity-providers': () => problem(403, 'reconfirmation_required'),
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: () =>
          problem(403, 'reconfirmation_required'),
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Disable')
    await press(question(wrapper), 'Disable')
    expect(card(wrapper, 'Acme ID').get('[role="alert"]').text()).toContain(
      'Changing an identity provider needs a recent sign-in',
    )

    await press(wrapper, 'Add identity provider')
    await save(wrapper)
    expect(dialog(wrapper).get('[role="alert"]').text()).toContain(
      'Saving an identity provider needs a recent sign-in',
    )
  })

  it('says a refusal in a toast when the dialog was closed meanwhile', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, messages } = await opened({
      routes: {
        'POST /api/v1/admin/identity-providers': () =>
          new Promise<Response>((done) => (answer = done)),
      },
    })
    await press(wrapper, 'Add identity provider')
    await save(wrapper)
    await press(dialog(wrapper), 'Cancel')
    answer(problem(500, 'internal_error'))
    await flushPromises()

    expect(messages()).toEqual([
      'error: Saving the identity provider failed. Something went wrong on the server. Try again.',
    ])
  })
})

describe('the identity providers page, changing', () => {
  it('cannot change the issuer, and leaves the secret and whether it is enabled alone', async () => {
    const { wrapper, fetch, messages } = await opened()
    await press(card(wrapper, 'Corp'), 'Edit')

    expect(field(wrapper, 'issuer').attributes('readonly')).toBeDefined()
    expect(dialog(wrapper).find('input[name="enabled"]').exists()).toBe(false)
    expect(address(dialog(wrapper)).element.value).toBe(corp.redirect_uri)
    await fill(wrapper, { display_name: 'Corporate' })
    await save(wrapper)

    expect(await sent(fetch)[0]!.json()).toEqual({
      slug: 'corp',
      display_name: 'Corporate',
      client_id: 'corp-client',
      scopes: ['openid'],
    })
    expect(messages()).toEqual(['success: Corporate is saved.'])
  })

  it('says that a new slug changes the address to register', async () => {
    const { wrapper } = await opened()
    await press(card(wrapper, 'Acme ID'), 'Edit')
    expect(dialog(wrapper).find('[data-slug-changed]').exists()).toBe(false)

    await fill(wrapper, { slug: 'acme' })

    expect(dialog(wrapper).get('[data-slug-changed]').text()).toContain(
      'Register the new address at the provider',
    )
    expect(address(dialog(wrapper)).element.value).toBe(
      'https://tones.example.com/auth/oidc/acme/callback',
    )
  })

  it('closes, and says why, when the provider was removed meanwhile', async () => {
    let gone = false
    const { wrapper, messages } = await opened({
      routes: {
        'GET /api/v1/admin/identity-providers': () => Response.json(gone ? [] : [acme]),
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: () => {
          gone = true

          return problem(404, 'not_found', 'No identity provider has this ID.')
        },
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Edit')
    await save(wrapper)

    expect(dialogOpen(wrapper)).toBe(false)
    expect(messages()).toEqual(['error: No identity provider has this ID.'])
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('replaces the secret only when one is typed, and says to give a new one that cannot be read', async () => {
    const { wrapper, fetch } = await opened({
      routes: {
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: () =>
          problemWithFields(
            [
              {
                field: 'client_secret',
                message:
                  'The stored client secret cannot be read with the configured keys. Give a new one.',
              },
            ],
            422,
            'invalid_provider',
          ),
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Edit')
    expect(dialog(wrapper).text()).toContain('A client secret is set.')
    await fill(wrapper, { slug: 'acme' })
    await save(wrapper)

    expect(await sent(fetch)[0]!.json()).not.toHaveProperty('client_secret')
    expect(dialog(wrapper).text()).toContain('Give a new one.')
    expect(document.activeElement).toBe(field(wrapper, 'client_secret').element)
  })
})

describe('the identity providers page, disabling and deleting', () => {
  it('asks before it disables, and changes nothing when the answer is no', async () => {
    const { wrapper, fetch } = await opened()
    await press(card(wrapper, 'Acme ID'), 'Disable')

    expect(question(wrapper).text()).toContain('Disable Acme ID?')
    expect(document.activeElement?.textContent?.trim()).toBe('Cancel')
    await press(question(wrapper), 'Cancel')
    expect(sent(fetch)).toEqual([])
  })

  it('disables without a new secret, and enables again without a question', async () => {
    const { wrapper, fetch, messages } = await opened()
    await press(card(wrapper, 'Acme ID'), 'Disable')
    await press(question(wrapper), 'Disable')

    expect(await sent(fetch)[0]!.json()).toEqual({
      slug: 'acme-id',
      display_name: 'Acme ID',
      client_id: 'tonesmith',
      scopes: acme.scopes,
      enabled: false,
    })
    expect(card(wrapper, 'Acme ID').text()).toContain('Disabled')
    expect(document.activeElement?.textContent?.trim()).toBe('Enable')

    await press(card(wrapper, 'Acme ID'), 'Enable')
    expect(wrapper.find('dialog[open]').exists()).toBe(false)
    expect(card(wrapper, 'Acme ID').text()).toContain('Enabled')
    expect(messages()).toEqual(['success: Acme ID is disabled.', 'success: Acme ID is enabled.'])
  })

  it('asks before it deletes, and goes to the heading once the provider is gone', async () => {
    const { wrapper, messages } = await opened()
    await press(card(wrapper, 'Acme ID'), 'Delete')
    expect(question(wrapper).text()).toContain('cannot be undone')
    await press(question(wrapper), 'Delete provider')

    expect(wrapper.text()).not.toContain('Acme ID')
    expect(messages()).toEqual(['success: Acme ID is deleted.'])
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it.each([
    [
      'last_sign_in_method',
      'Some users have no way to sign in but this provider. They must link another provider first.',
    ],
    [
      'password_sign_in_off',
      'This is the last enabled identity provider and password sign-in is turned off. Turn password sign-in on first.',
    ],
  ])('says what to do at the provider when the server refuses with %s', async (code, detail) => {
    const refuse = () => problem(409, code, detail)
    const { wrapper } = await opened({
      routes: {
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: refuse,
        [`DELETE /api/v1/admin/identity-providers/${acme.id}`]: refuse,
      },
    })

    for (const [open, confirm] of [
      ['Disable', 'Disable'],
      ['Delete', 'Delete provider'],
    ] as const) {
      await press(card(wrapper, 'Acme ID'), open)
      await press(question(wrapper), confirm)

      expect(card(wrapper, 'Acme ID').get('[role="alert"]').text()).toContain(detail)
    }
    expect(card(wrapper, 'Acme ID').find('a[href="/settings/admin/instance"]').exists()).toBe(
      code === 'password_sign_in_off',
    )
  })

  it('says a refusal in a toast when the page was left meanwhile', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, router, messages } = await opened({
      routes: {
        [`DELETE /api/v1/admin/identity-providers/${acme.id}`]: () =>
          new Promise<Response>((done) => (answer = done)),
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Delete')
    await press(question(wrapper), 'Delete provider')
    await router.push('/settings/account')
    await flushPromises()
    answer(problem(500, 'internal_error'))
    await flushPromises()

    expect(messages()).toEqual([
      'error: Changing Acme ID failed. Something went wrong on the server. Try again.',
    ])
  })

  it('says in a toast that a provider that is gone could not be changed', async () => {
    let gone = false
    const { wrapper, messages } = await opened({
      routes: {
        'GET /api/v1/admin/identity-providers': () => Response.json(gone ? [] : [acme]),
        [`DELETE /api/v1/admin/identity-providers/${acme.id}`]: () => {
          gone = true

          return problem(404, 'not_found', 'No identity provider has this ID.')
        },
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Delete')
    await press(question(wrapper), 'Delete provider')

    expect(messages()).toEqual(['error: No identity provider has this ID.'])
  })
})

describe('the identity providers page, its look', () => {
  const outline = buttonVariants({ variant: 'outline' })
  const warning = alertVariants({ variant: 'warning' })
  const failed = alertVariants({ variant: 'destructive' })

  it('takes it from the recipes in the list', async () => {
    const { wrapper } = await opened({
      routes: {
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: () =>
          problem(409, 'password_sign_in_off', 'Turn password sign-in on first.'),
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Disable')
    await press(question(wrapper), 'Disable')

    expect(classesOf(wrapper.get('h3'))).toBe('title-section')
    for (const classes of each(wrapper, 'h4')) {
      expect(classes).toBe('title-sub')
    }
    for (const classes of each(wrapper, 'ul[aria-labelledby="providers-heading"] > li')) {
      expect(classes).toBe('flex flex-col gap-2 rounded-lg border border-border p-4')
    }
    for (const classes of each(wrapper, 'dt')) {
      expect(classes).toBe('font-semibold')
    }
    for (const classes of each(wrapper, 'li button')) {
      expect(classes).toBe(outline)
    }
    const add = wrapper.findAll('button').find((b) => b.text() === 'Add identity provider')!
    expect(classesOf(add)).toBe(buttonVariants())
    const unset = card(wrapper, 'Corp')
      .findAll('p')
      .find((p) => p.text().startsWith('Nobody can sign in'))!
    expect(classesOf(unset)).toBe(warning)
    expect(unset.attributes('role')).toBeUndefined()
    expect(classesOf(card(wrapper, 'Acme ID').get('[role="alert"]'))).toBe(failed)
    expect(classesOf(card(wrapper, 'Acme ID').get('a'))).toBe(linkClass)
    const address = card(wrapper, 'Acme ID')
    expect(classesOf(address.get('label'))).toBe('font-semibold')
    expect(classesOf(address.get('input[name="redirect_uri"]'))).toBe(`${inputClass} font-mono`)
    expectNewLook(wrapper)
  })

  it('takes it from the recipes in the dialog of a provider', async () => {
    const { wrapper } = await opened({
      routes: {
        'POST /api/v1/admin/identity-providers': () =>
          problemWithFields(
            [{ field: 'issuer', message: 'Use the HTTPS issuer URL.' }],
            422,
            'invalid_provider',
          ),
      },
    })
    await press(wrapper, 'Add identity provider')

    expect(classesOf(field(wrapper, 'enabled'))).toBe(checkboxClass)
    const unaddressed = dialog(wrapper)
      .findAll('p')
      .find((p) => p.text().startsWith('The redirect address'))!
    expect(classesOf(unaddressed)).toBe('text-sm text-muted-foreground')

    await save(wrapper)

    expect(classesOf(field(wrapper, 'issuer'))).toBe(inputClass)
    expect(classesOf(dialog(wrapper).get('label'))).toBe('font-semibold')
    for (const classes of each(dialog(wrapper), '[data-hint]')) {
      expect(classes).toBe('text-sm text-muted-foreground')
    }
    const [error] = field(wrapper, 'issuer').attributes('aria-describedby')!.split(' ')
    expect(classesOf(dialog(wrapper).get(`[id="${error}"]`))).toBe('text-destructive')
    expect(classesOf(dialog(wrapper).get('button[type="submit"]'))).toBe(buttonVariants())
    const cancel = dialog(wrapper)
      .findAll('button')
      .find((b) => b.text() === 'Cancel')!
    expect(classesOf(cancel)).toBe(buttonVariants({ variant: 'ghost' }))
    expectNewLook(wrapper)
  })

  it('takes it from the recipes for a changed slug and a refusal of the whole form', async () => {
    const { wrapper } = await opened({
      routes: {
        [`PUT /api/v1/admin/identity-providers/${acme.id}`]: () => problem(500, 'internal_error'),
      },
    })
    await press(card(wrapper, 'Acme ID'), 'Edit')
    await fill(wrapper, { slug: 'acme' })
    await save(wrapper)

    expect(classesOf(dialog(wrapper).get('[data-slug-changed]'))).toBe(warning)
    expect(classesOf(dialog(wrapper).get('[role="alert"]'))).toBe(failed)
    expectNewLook(wrapper)
  })
})
