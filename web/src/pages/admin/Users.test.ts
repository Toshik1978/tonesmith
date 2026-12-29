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
import { inputClass } from '../../components/ui/field'
import { linkClass } from '../../components/ui/link'
import { classesOf, each, expectNewLook } from '../../testing/newLook'

// What an administrator does to users and invites, and that a question comes before what locks somebody out or cannot
// be undone (001/FR-056).

type AdminUser = components['schemas']['AdminUser']
type Invite = components['schemas']['Invite']

const inviteURL = `https://app.example.com/link#${'T'.repeat(43)}`
const resetURL = `https://app.example.com/link#${'R'.repeat(43)}`
const resetExpires = '2027-01-06T00:00:00Z'

const admin: AdminUser = {
  id: '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10',
  email: 'admin@example.com',
  display_name: 'Ada Admin',
  status: 'active',
  is_admin: true,
  has_authenticator: false,
  sign_in_methods: ['password'],
  created_at: '2026-01-02T03:04:05Z',
  last_sign_in_at: '2026-01-03T03:04:05Z',
  reset_link_expires_at: null,
}

const olive: AdminUser = {
  id: '3c1d9a52-7f0e-4b6a-9c58-2d4e6f8a0b1c',
  email: 'olive@example.com',
  display_name: 'Olive Other',
  status: 'active',
  is_admin: false,
  has_authenticator: false,
  sign_in_methods: ['password'],
  created_at: '2026-02-03T04:05:06Z',
  last_sign_in_at: null,
  reset_link_expires_at: null,
}

const pending: Invite = {
  id: '6a3e1c0d-1b2c-4d5e-8f90-a1b2c3d4e5f6',
  email: 'pending@example.com',
  created_at: '2026-01-04T00:00:00Z',
  expires_at: '2026-01-11T00:00:00Z',
}

const newInviteID = '7b4f2d1e-2c3d-4e5f-9a01-b2c3d4e5f6a7'

type Responder = (request: Request) => Response | Promise<Response>

interface Options {
  // users the server holds besides the signed-in administrator.
  others?: AdminUser[]
  // routes that replace the server's answers.
  routes?: Record<string, Responder>
  me?: Responder
}

const noContent = () => new Response(null, { status: 204 })

// opened mounts the application's router view on the Users page, signed in as an administrator, with a stubbed server
// that keeps the invites and the accounts.
async function opened(options: Options = {}) {
  let invites: Invite[] = [pending]
  let users: AdminUser[] = [admin, ...(options.others ?? [])]
  const change = (id: string, to: Partial<AdminUser>) => {
    users = users.map((user) => (user.id === id ? { ...user, ...to } : user))
  }
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': options.me ?? (() => meResponse()),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/admin/users': () => Response.json({ users, invites }),
    'POST /api/v1/admin/invites': async (request) => {
      const { email } = (await request.clone().json()) as { email: string }
      invites = [...invites, { ...pending, id: newInviteID, email }]

      return Response.json(
        { id: newInviteID, url: inviteURL, expires_at: pending.expires_at },
        { status: 201 },
      )
    },
    ...Object.fromEntries(
      [pending.id, newInviteID].map((id) => [
        `DELETE /api/v1/admin/invites/${id}`,
        () => {
          invites = invites.filter((invite) => invite.id !== id)

          return noContent()
        },
      ]),
    ),
    ...Object.fromEntries(
      users.flatMap(({ id }): [string, Responder][] => [
        [
          `PUT /api/v1/admin/users/${id}/status`,
          async (request) => {
            change(id, (await request.clone().json()) as Pick<AdminUser, 'status'>)

            return noContent()
          },
        ],
        [
          `POST /api/v1/admin/users/${id}/reset-link`,
          () => {
            change(id, { reset_link_expires_at: resetExpires })

            return Response.json(
              { id: newInviteID, url: resetURL, expires_at: resetExpires },
              { status: 201 },
            )
          },
        ],
        [
          `DELETE /api/v1/admin/users/${id}/reset-link`,
          () => {
            change(id, { reset_link_expires_at: null })

            return noContent()
          },
        ],
        [`DELETE /api/v1/admin/users/${id}/sessions`, noContent],
        [
          `DELETE /api/v1/admin/users/${id}`,
          () => {
            users = users.filter((user) => user.id !== id)

            return noContent()
          },
        ],
      ]),
    ),
    ...options.routes,
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/admin/users')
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

const requested = (fetch: Page['fetch']) =>
  fetch.mock.calls.map(([r]) => `${r.method} ${new URL(r.url).pathname}`)

const changes = (fetch: Page['fetch']) => requested(fetch).filter((call) => !call.startsWith('GET'))

const section = (wrapper: Wrapper, heading: string) =>
  wrapper
    .findAll('section[aria-labelledby]')
    .find(
      (candidate) =>
        wrapper.find(`[id="${candidate.attributes('aria-labelledby')}"]`).text() === heading,
    )!

const accounts = (wrapper: Wrapper) => section(wrapper, 'Accounts')
const invitesList = (wrapper: Wrapper) => section(wrapper, 'Pending invites')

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
const asked = (wrapper: Wrapper) => wrapper.find('dialog[open][role="alertdialog"]').exists()
const details = (wrapper: Wrapper) => wrapper.get('dialog[open]:not([role="alertdialog"])')
const detailsOpen = (wrapper: Wrapper) =>
  wrapper.find('dialog[open]:not([role="alertdialog"])').exists()

// manage opens the dialog of the account named name and returns it.
async function manage(wrapper: Wrapper, name: string) {
  const button = wrapper.get(`button[aria-label^="Manage ${name} ("]`)
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()

  return details(wrapper)
}

const actions = (dialog: ReturnType<typeof details>) =>
  dialog
    .findAll('button')
    .map((button) => button.text())
    .filter((text) => text !== '\u00d7' && text !== 'Copy link')

async function invite(wrapper: Wrapper, email: string) {
  await wrapper.get('input[name="email"]').setValue(email)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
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

afterEach(() => {
  vi.restoreAllMocks()
})

describe('users page', () => {
  it('lists the accounts with their facts, and the pending invites', async () => {
    const { wrapper } = await opened({ others: [{ ...olive, status: 'disabled' }] })

    const rows = accounts(wrapper).findAll('li')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('Ada Admin')
    expect(rows[0]!.text()).toContain('Administrator')
    expect(rows[1]!.text()).toContain('olive@example.com')
    expect(rows[1]!.text()).toContain('User')
    expect(rows[1]!.text()).toContain('Disabled')
    expect(rows[1]!.text()).toContain('Never')
    expect(rows[1]!.get('time').attributes('datetime')).toBe(olive.created_at)
    expect(invitesList(wrapper).text()).toContain('pending@example.com')
    expect(invitesList(wrapper).get('time').attributes('datetime')).toBe(pending.expires_at)
  })

  it('says that it loads until the answer is there', async () => {
    const { wrapper } = await opened({
      routes: { 'GET /api/v1/admin/users': () => new Promise<Response>(() => {}) },
    })

    expect(wrapper.findComponent(LoadingMessage).props('text')).toBe('Loading the users…')
    expect(wrapper.text()).not.toContain('No pending invites.')
  })

  it('says so when no invite is pending', async () => {
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/users': () => Response.json({ users: [admin], invites: [] }),
      },
    })

    expect(invitesList(wrapper).text()).toContain('No pending invites.')
  })

  it('says so when the users cannot be loaded, and loads them again on request', async () => {
    let failing = true
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/users': () =>
          failing ? problem(500, 'internal_error') : Response.json({ users: [admin], invites: [] }),
      },
    })
    expect(wrapper.get('[role="alert"]').text()).toBe('The users could not be loaded.')

    failing = false
    await press(wrapper, 'Try again')

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(accounts(wrapper).text()).toContain('Ada Admin')
    expect(document.activeElement?.textContent?.trim()).toBe('Users')
  })

  it('shows the refusal of the server, with no other try, to who is no administrator', async () => {
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/users': () => problem(403, 'forbidden', 'For administrators only.'),
      },
    })

    expect(wrapper.get('[role="alert"]').text()).toBe('For administrators only.')
    expect(wrapper.find('[data-action="retry"]').exists()).toBe(false)
  })

  it('leads to the sign-in page, to return afterwards, when the session has ended', async () => {
    let calls = 0
    const { router, messages } = await opened({
      me: () => (calls++ === 0 ? meResponse() : problem(401, 'unauthenticated')),
      routes: { 'GET /api/v1/admin/users': () => problem(401, 'unauthenticated') },
    })

    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/settings/admin/users')
    expect(messages()).toEqual(['info: Your session has ended. Sign in again.'])
  })
})

describe('users page, while password sign-in is off', () => {
  const options = 'GET /api/v1/auth/options'
  const off = () => Response.json({ password_sign_in: false, passkeys: true, providers: [] })

  it('offers no reset link and says why', async () => {
    const { wrapper } = await opened({ others: [olive], routes: { [options]: off } })
    const dialog = await manage(wrapper, 'Olive Other')

    expect(actions(dialog)).not.toContain('Issue reset link')
    expect(dialog.text()).toContain('no reset link can be issued')
    expect(dialog.find('a[href="/settings/admin/instance"]').exists()).toBe(true)
    expect(dialog.text()).not.toContain('A new reset link ends')
  })

  it('says nothing of a new link when one that is open is revoked', async () => {
    const { wrapper } = await opened({
      others: [{ ...olive, reset_link_expires_at: resetExpires }],
      routes: { [options]: off },
    })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Revoke reset link')

    expect(question(wrapper).text()).toContain('The link stops working.')
    expect(question(wrapper).text()).not.toContain('issue a new one')
  })

  it('takes the button away when the server says that it was turned off meanwhile', async () => {
    let on = true
    const { wrapper } = await opened({
      others: [olive],
      routes: {
        [options]: () => Response.json({ password_sign_in: on, passkeys: true, providers: [] }),
        [`POST /api/v1/admin/users/${olive.id}/reset-link`]: () => {
          on = false

          return problem(403, 'password_sign_in_off', 'Password sign-in is turned off.')
        },
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Issue reset link')

    expect(actions(dialog)).not.toContain('Issue reset link')
    expect(dialog.text()).toContain('no reset link can be issued')
  })
})

describe('users page, invites', () => {
  it('invites an address, shows the link once and lists the invite', async () => {
    const { wrapper, fetch } = await opened()

    await invite(wrapper, 'new@example.com')

    const post = fetch.mock.calls.map(([r]) => r).find((r) => r.method === 'POST')!
    expect(await post.json()).toEqual({ email: 'new@example.com' })
    expect(post.headers.get('ToneSmith-Expected-User')).toBe(admin.id)
    const link = wrapper.get('input[name="invite_url"]')
    expect((link.element as HTMLInputElement).value).toBe(inviteURL)
    expect(wrapper.text()).toContain('shown only once')
    expect((wrapper.get('input[name="email"]').element as HTMLInputElement).value).toBe('')
    expect(invitesList(wrapper).text()).toContain('new@example.com')
  })

  it('announces that the link has appeared, and leaves the focus on the button', async () => {
    const { wrapper, messages } = await opened()
    const button = wrapper.get('form button[type="submit"]').element as HTMLButtonElement
    button.focus()

    await invite(wrapper, 'new@example.com')

    expect(messages()).toEqual([
      'success: The invite for new@example.com is created. Its link is shown below the form, this once.',
    ])
    expect(document.activeElement).toBe(button)
  })

  it('keeps the link only as long as the page shows it, and never stores it', async () => {
    const setItem = vi.spyOn(Storage.prototype, 'setItem')
    const { wrapper, router } = await opened()
    await invite(wrapper, 'new@example.com')

    await router.push('/')
    await router.push('/settings/admin/users')
    await flushPromises()

    expect(wrapper.find('input[name="invite_url"]').exists()).toBe(false)
    expect(setItem).not.toHaveBeenCalled()
    expect(router.currentRoute.value.fullPath).toBe('/settings/admin/users')
  })

  it('hides the link when the administrator is done, with the focus on the heading', async () => {
    const { wrapper } = await opened()
    await invite(wrapper, 'new@example.com')

    await press(wrapper, 'Done')

    expect(wrapper.find('input[name="invite_url"]').exists()).toBe(false)
    expect(document.activeElement?.textContent?.trim()).toBe('Invite someone')
  })

  it.each([
    [
      'has an account already',
      () => problem(409, 'email_taken', 'An account with this email already exists.'),
      'An account with this email already exists.',
    ],
    [
      'is no address',
      () => problemWithFields([{ field: 'email', message: 'Enter an email address.' }]),
      'Enter an email address.',
    ],
  ])('says at the field that the address %s', async (_, answer, message) => {
    const { wrapper } = await opened({ routes: { 'POST /api/v1/admin/invites': answer } })

    await invite(wrapper, 'admin@example.com')

    const email = wrapper.get('input[name="email"]')
    expect(email.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${email.attributes('aria-describedby')}"]`).text()).toBe(message)
    expect(document.activeElement).toBe(email.element)
  })

  it('says in the form that something went wrong otherwise', async () => {
    const { wrapper } = await opened({
      routes: { 'POST /api/v1/admin/invites': () => problem(500, 'internal_error') },
    })

    await invite(wrapper, 'new@example.com')

    expect(wrapper.get('form [role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
  })

  it('leads through a recent sign-in when the last one is too old', async () => {
    const { wrapper } = await opened({
      routes: { 'POST /api/v1/admin/invites': () => problem(403, 'reconfirmation_required') },
    })
    await invite(wrapper, 'new@example.com')

    expect(wrapper.get('[role="alert"]').text()).toContain(
      'Inviting someone needs a recent sign-in',
    )
  })

  it('sends one request however often the form is submitted while it runs', async () => {
    const { wrapper, fetch } = await opened({
      routes: { 'POST /api/v1/admin/invites': () => new Promise<Response>(() => {}) },
    })

    await invite(wrapper, 'new@example.com')
    await invite(wrapper, 'new@example.com')

    expect(changes(fetch)).toEqual(['POST /api/v1/admin/invites'])
    expect(wrapper.get('input[name="email"]').attributes('readonly')).toBeDefined()
  })

  it('asks before it revokes an invite, and revokes once confirmed', async () => {
    const { wrapper, fetch, messages } = await opened()

    await press(invitesList(wrapper), 'Revoke invite')
    expect(question(wrapper).text()).toContain('Revoke the invite for pending@example.com?')
    expect(question(wrapper).text()).toContain('The link stops working')
    await press(question(wrapper), 'Cancel')
    expect(changes(fetch)).toEqual([])

    await press(invitesList(wrapper), 'Revoke invite')
    await press(question(wrapper), 'Revoke invite')

    expect(changes(fetch)).toEqual([`DELETE /api/v1/admin/invites/${pending.id}`])
    expect(invitesList(wrapper).text()).toContain('No pending invites.')
    expect(messages()).toEqual(['success: The invite for pending@example.com is revoked.'])
    expect(document.activeElement?.textContent?.trim()).toBe('Pending invites')
  })

  it('takes the shown link away when its invite is revoked', async () => {
    const { wrapper } = await opened()
    await invite(wrapper, 'new@example.com')

    await wrapper
      .findAll('button')
      .filter((button) => button.text() === 'Revoke invite')[1]!
      .trigger('click')
    await press(question(wrapper), 'Revoke invite')

    expect(wrapper.find('input[name="invite_url"]').exists()).toBe(false)
  })

  it('shows the refusal of the server when an invite cannot be revoked', async () => {
    const { wrapper } = await opened({
      routes: {
        [`DELETE /api/v1/admin/invites/${pending.id}`]: () =>
          problem(404, 'not_found', 'No pending invite has this ID.'),
      },
    })

    await press(invitesList(wrapper), 'Revoke invite')
    await press(question(wrapper), 'Revoke invite')

    expect(invitesList(wrapper).get('[role="alert"]').text()).toBe('No pending invite has this ID.')
  })
})

describe('users page, one account', () => {
  it('shows the facts of the account and what can be done to it', async () => {
    const { wrapper } = await opened({ others: [olive] })

    const dialog = await manage(wrapper, 'Olive Other')

    expect(dialog.get('h2').text()).toBe('Olive Other')
    expect(dialog.text()).toContain('olive@example.com')
    expect(dialog.text()).toContain('Active')
    expect(dialog.text()).not.toContain('Open reset link')
    expect(actions(dialog)).toEqual([
      'Disable',
      'Issue reset link',
      'End sessions',
      'Delete account',
    ])
  })

  it('shows an open reset link and until when it is valid, and only then offers to revoke it', async () => {
    const { wrapper } = await opened({
      others: [{ ...olive, reset_link_expires_at: resetExpires }],
    })

    const dialog = await manage(wrapper, 'Olive Other')

    expect(dialog.text()).toContain('Open reset link')
    expect(dialog.findAll('time').map((time) => time.attributes('datetime'))).toContain(
      resetExpires,
    )
    expect(actions(dialog)).toContain('Revoke reset link')
  })

  it('offers neither disabling nor deletion nor a reset link on one’s own account', async () => {
    const { wrapper } = await opened()

    const dialog = await manage(wrapper, 'Ada Admin')

    expect(actions(dialog)).toEqual(['End sessions'])
    expect(dialog.text()).toContain('You cannot disable or delete your own account.')
    expect(dialog.text()).toContain('Change your own password under Account.')
  })

  it.each([
    ['Disable', 'Disable Olive Other?', 'signed out everywhere', 'Disable'],
    ['End sessions', 'End the sessions of Olive Other?', 'signed out everywhere', 'End sessions'],
    ['Delete account', 'Delete Olive Other?', 'cannot be undone', 'Delete account'],
    ['Revoke reset link', 'Revoke the reset link of Olive Other?', 'stops working', 'Revoke link'],
  ])('asks before %s and sends nothing until confirmed', async (action, title, says) => {
    const { wrapper, fetch } = await opened({
      others: [{ ...olive, reset_link_expires_at: resetExpires }],
    })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, action)

    expect(question(wrapper).get('h2').text()).toBe(title)
    expect(question(wrapper).text()).toContain(says)
    await press(question(wrapper), 'Cancel')
    expect(changes(fetch)).toEqual([])
    expect(document.activeElement?.textContent?.trim()).toBe(action)
  })

  it('disables the account once confirmed, says so and keeps the focus', async () => {
    const { wrapper, fetch, messages } = await opened({ others: [olive] })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Disable')
    await press(question(wrapper), 'Disable')

    const put = fetch.mock.calls.map(([r]) => r).find((r) => r.method === 'PUT')!
    expect(await put.json()).toEqual({ status: 'disabled' })
    expect(put.headers.get('ToneSmith-Expected-User')).toBe(admin.id)
    expect(messages()).toEqual(['success: Olive Other is disabled.'])
    expect(accounts(wrapper).text()).toContain('Disabled')
    expect(document.activeElement?.textContent?.trim()).toBe('Enable')
  })

  it('enables a disabled account without asking', async () => {
    const { wrapper, messages } = await opened({ others: [{ ...olive, status: 'disabled' }] })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Enable')

    expect(asked(wrapper)).toBe(false)
    expect(messages()).toEqual(['success: Olive Other is enabled.'])
    expect(document.activeElement?.textContent?.trim()).toBe('Disable')
  })

  it('issues a reset link, shows it once and then offers to revoke it', async () => {
    const setItem = vi.spyOn(Storage.prototype, 'setItem')
    const { wrapper, messages } = await opened({ others: [olive] })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Issue reset link')

    expect((dialog.get('input[name="reset_url"]').element as HTMLInputElement).value).toBe(resetURL)
    expect(dialog.text()).toContain('shown only once')
    expect(messages()).toEqual([
      'success: A reset link is issued for Olive Other. It is shown below the actions, this once.',
    ])
    expect(actions(dialog)).toContain('Revoke reset link')

    await dialog.get('button[aria-label="Close"]').trigger('click')
    const reopened = await manage(wrapper, 'Olive Other')

    expect(reopened.find('input[name="reset_url"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain(resetURL)
    expect(setItem).not.toHaveBeenCalled()
  })

  it('leads through a recent sign-in when the last one is too old for a reset link', async () => {
    const { wrapper } = await opened({
      others: [olive],
      routes: {
        [`POST /api/v1/admin/users/${olive.id}/reset-link`]: () =>
          problem(403, 'reconfirmation_required'),
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Issue reset link')

    expect(dialog.get('[role="alert"]').text()).toContain('This change needs a recent sign-in')
    expect(actions(dialog)).toContain('Sign out and sign in again')
  })

  it('does not show a link that arrives after its dialog was closed', async () => {
    let answer!: (response: Response) => void
    const { wrapper, messages } = await opened({
      others: [olive],
      routes: {
        [`POST /api/v1/admin/users/${olive.id}/reset-link`]: () =>
          new Promise<Response>((resolve) => (answer = resolve)),
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Issue reset link')
    await dialog.get('button[aria-label="Close"]').trigger('click')
    const reopened = await manage(wrapper, 'Olive Other')

    answer(
      Response.json({ id: newInviteID, url: resetURL, expires_at: resetExpires }, { status: 201 }),
    )
    await flushPromises()

    expect(reopened.find('input[name="reset_url"]').exists()).toBe(false)
    expect(messages()).toEqual([
      'success: A reset link is issued for Olive Other.',
      'info: The reset link for Olive Other is not shown, as the dialog was closed. Issue another one.',
    ])
  })

  it.each([
    [
      'a failure of the server',
      500,
      'internal_error',
      'Something went wrong on the server. Try again.',
    ],
    ['the account being gone', 404, 'not_found', 'No account has this ID.'],
  ])(
    'says nothing of a link when none was issued, after %s and a closed dialog',
    async (_, status, code, says) => {
      let answer!: (response: Response) => void
      let gone = false
      const { wrapper, messages } = await opened({
        others: [olive],
        routes: {
          'GET /api/v1/admin/users': () =>
            Response.json({ users: gone ? [admin] : [admin, olive], invites: [] }),
          [`POST /api/v1/admin/users/${olive.id}/reset-link`]: () =>
            new Promise<Response>((resolve) => (answer = resolve)),
        },
      })
      const dialog = await manage(wrapper, 'Olive Other')
      await press(dialog, 'Issue reset link')
      await dialog.get('button[aria-label="Close"]').trigger('click')

      gone = status === 404
      answer(problem(status, code, says))
      await flushPromises()

      expect(messages()).toEqual([`error: ${says}`])
    },
  )

  it('does not say that a shown link was not shown when the dialog closes while the list loads', async () => {
    let listed = 0
    const { wrapper, messages } = await opened({
      others: [olive],
      routes: {
        'GET /api/v1/admin/users': () =>
          listed++ === 0
            ? Response.json({ users: [admin, olive], invites: [] })
            : new Promise<Response>(() => {}),
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Issue reset link')
    expect(dialog.find('input[name="reset_url"]').exists()).toBe(true)

    await dialog.get('button[aria-label="Close"]').trigger('click')
    await flushPromises()

    expect(messages()).toEqual([
      'success: A reset link is issued for Olive Other. It is shown below the actions, this once.',
    ])
  })

  it('revokes the open reset link once confirmed, and takes a shown link away', async () => {
    const { wrapper, fetch, messages } = await opened({ others: [olive] })
    const dialog = await manage(wrapper, 'Olive Other')
    await press(dialog, 'Issue reset link')

    await press(dialog, 'Revoke reset link')
    await press(question(wrapper), 'Revoke link')

    expect(changes(fetch)).toContain(`DELETE /api/v1/admin/users/${olive.id}/reset-link`)
    expect(messages()).toContain('success: The reset link of Olive Other is revoked.')
    expect(dialog.find('input[name="reset_url"]').exists()).toBe(false)
    expect(actions(dialog)).not.toContain('Revoke reset link')
    // The button is gone with the link, so the focus goes to the heading of the actions.
    expect(document.activeElement?.textContent?.trim()).toBe('Actions')
  })

  it('ends the sessions once confirmed', async () => {
    const { wrapper, fetch, messages, router } = await opened({ others: [olive] })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'End sessions')
    await press(question(wrapper), 'End sessions')

    expect(changes(fetch)).toEqual([`DELETE /api/v1/admin/users/${olive.id}/sessions`])
    expect(messages()).toEqual(['success: The sessions of Olive Other are ended.'])
    expect(router.currentRoute.value.name).toBe('admin-users')
  })

  it('leads to the sign-in page after ending one’s own sessions', async () => {
    let calls = 0
    const { wrapper, router } = await opened({
      me: () => (calls++ === 0 ? meResponse() : problem(401, 'unauthenticated')),
    })
    const dialog = await manage(wrapper, 'Ada Admin')

    await press(dialog, 'End sessions')
    expect(question(wrapper).text()).toContain('this browser')
    await press(question(wrapper), 'End sessions')

    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('deletes the account once confirmed, closes the dialog and goes to the list', async () => {
    const { wrapper, messages } = await opened({ others: [olive] })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Delete account')
    await press(question(wrapper), 'Delete account')

    expect(detailsOpen(wrapper)).toBe(false)
    expect(accounts(wrapper).text()).not.toContain('Olive Other')
    expect(messages()).toEqual(['success: Olive Other is deleted.'])
    expect(document.activeElement?.textContent?.trim()).toBe('Accounts')
  })

  it.each([
    [409, 'last_admin', 'This would leave the instance without an active administrator.'],
    [403, 'forbidden', 'For administrators only.'],
  ])('shows the refusal of the server (%i %s) in the dialog', async (status, code, detail) => {
    const { wrapper, messages } = await opened({
      others: [olive],
      routes: { [`DELETE /api/v1/admin/users/${olive.id}`]: () => problem(status, code, detail) },
    })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Delete account')
    await press(question(wrapper), 'Delete account')

    expect(dialog.get('[role="alert"]').text()).toBe(detail)
    expect(messages()).toEqual([])
    expect(document.activeElement?.textContent?.trim()).toBe('Delete account')
  })

  it('says that an account is gone in a toast, as its dialog closes', async () => {
    let listed = 0
    const { wrapper, messages } = await opened({
      others: [olive],
      routes: {
        'GET /api/v1/admin/users': () =>
          Response.json({ users: listed++ === 0 ? [admin, olive] : [admin], invites: [] }),
        [`PUT /api/v1/admin/users/${olive.id}/status`]: () =>
          problem(404, 'not_found', 'No account has this ID.'),
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'Disable')
    await press(question(wrapper), 'Disable')

    expect(detailsOpen(wrapper)).toBe(false)
    expect(messages()).toEqual(['error: No account has this ID.'])
    expect(document.activeElement?.textContent?.trim()).toBe('Accounts')
  })

  it('leads to the sign-in page when an action finds the session ended', async () => {
    let calls = 0
    const { wrapper, router } = await opened({
      others: [olive],
      me: () => (calls++ === 0 ? meResponse() : problem(401, 'unauthenticated')),
      routes: {
        [`DELETE /api/v1/admin/users/${olive.id}/sessions`]: () => problem(401, 'unauthenticated'),
      },
    })
    const dialog = await manage(wrapper, 'Olive Other')

    await press(dialog, 'End sessions')
    await press(question(wrapper), 'End sessions')

    expect(router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('users page, the authenticator app of an account', () => {
  const protectedUser: AdminUser = { ...olive, has_authenticator: true }
  const route = `DELETE /api/v1/admin/users/${olive.id}/authenticator`

  // removal holds the account as protected until it is removed.
  function removal(answer: () => Response = noContent) {
    let protects = true

    return {
      others: [protectedUser],
      routes: {
        'GET /api/v1/admin/users': () =>
          Response.json({
            users: [admin, { ...olive, has_authenticator: protects }],
            invites: [],
          }),
        [route]: () => {
          const response = answer()
          protects = !response.ok

          return response
        },
      },
    }
  }

  it.each<[AdminUser['sign_in_methods'], string]>([
    [['password'], 'Password'],
    [['passkey'], 'Passkey'],
    [['password', 'passkey'], 'Password, passkey'],
    [['password', 'provider'], 'Password, identity provider'],
    [[], 'None'],
  ])('says in words how the account signs in: %j', async (methods, words) => {
    const { wrapper } = await opened({ others: [{ ...olive, sign_in_methods: methods }] })

    const dialog = await manage(wrapper, olive.display_name)

    const term = dialog.findAll('dt').find((found) => found.text() === 'Ways to sign in')!
    expect(term.element.nextElementSibling!.textContent!.trim()).toBe(words)
  })

  it('offers to remove it only where there is one', async () => {
    const { wrapper } = await opened({ others: [olive] })

    const dialog = await manage(wrapper, olive.display_name)

    expect(actions(dialog)).not.toContain('Remove authenticator app')
    expect(dialog.text()).toContain('Not set up')
  })

  it('removes it after a question that says the sessions end', async () => {
    const { wrapper, fetch, messages } = await opened(removal())
    const dialog = await manage(wrapper, olive.display_name)

    await press(dialog, 'Remove authenticator app')

    expect(question(wrapper).text()).toContain('signed out everywhere')
    expect(changes(fetch)).toEqual([])
    await press(question(wrapper), 'Remove authenticator app')

    expect(changes(fetch)).toEqual([route])
    expect(messages()).toEqual(['success: The authenticator app of Olive Other is removed.'])
    expect(actions(details(wrapper))).not.toContain('Remove authenticator app')
    expect(document.activeElement?.textContent?.trim()).toBe('Actions')
  })

  it('says why it could not be removed', async () => {
    const { wrapper } = await opened(removal(() => problem(404, 'not_found', 'No such account.')))
    const dialog = await manage(wrapper, olive.display_name)

    await press(dialog, 'Remove authenticator app')
    await press(question(wrapper), 'Remove authenticator app')

    expect(details(wrapper).get('[role="alert"]').text()).toBe('No such account.')
  })

  it('leaves one’s own to the Security section', async () => {
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/users': () =>
          Response.json({ users: [{ ...admin, has_authenticator: true }], invites: [] }),
      },
    })

    const dialog = await manage(wrapper, admin.display_name)

    expect(actions(dialog)).not.toContain('Remove authenticator app')
    expect(dialog.text()).toContain('Remove your own authenticator app under Security')
  })
})

describe('the Users page behind a login in front of the service', () => {
  const external = () => meResponse({ is_admin: true, external_auth: true })

  it('says where the users come from and offers no invites', async () => {
    const { wrapper } = await opened({ me: external })

    expect(wrapper.findAll('h4').map((h4) => h4.text())).toEqual(['Accounts'])
    expect(wrapper.find('input[name="email"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('TONESMITH_EXTERNAL_AUTH_USERS')
  })

  it('offers to disable and to delete an account, and nothing of the built-in login', async () => {
    const { wrapper, fetch } = await opened({
      me: external,
      others: [{ ...olive, has_authenticator: true, reset_link_expires_at: resetExpires }],
    })
    await wrapper.get('button[aria-label^="Manage Olive Other"]').trigger('click')
    await flushPromises()

    const dialog = wrapper.get('dialog[open]')
    expect(
      dialog.findAll('button:not([aria-label="Close"])').map((button) => button.text()),
    ).toEqual(['Disable', 'Delete account'])
    for (const word of ['uthenticator', 'eset link', 'sign in', 'Password']) {
      expect(dialog.text()).not.toContain(word)
    }

    await press(dialog, 'Disable')
    expect(wrapper.text()).toContain('They have no access until the account is enabled again.')
    await press(dialog, 'Delete account')
    expect(wrapper.text()).toContain('their next visit creates a new, empty account')
    expect(requested(fetch).some((call) => call.includes('/auth/'))).toBe(false)
  })
})

describe('users page, its look', () => {
  const outline = buttonVariants({ variant: 'outline' })
  const failed = alertVariants({ variant: 'destructive' })

  it('takes it from the recipes, in the lists and the form', async () => {
    const { wrapper } = await opened({
      others: [olive],
      routes: { 'POST /api/v1/admin/invites': () => problem(500, 'internal_error') },
    })
    await invite(wrapper, 'new@example.com')

    expect(classesOf(wrapper.get('h3'))).toBe('title-section')
    for (const classes of each(wrapper, 'h4')) {
      expect(classes).toBe('title-sub')
    }
    expect(classesOf(wrapper.get('form [role="alert"]'))).toBe(failed)
    expect(classesOf(wrapper.get('label'))).toBe('font-semibold')
    expect(classesOf(wrapper.get('input[name="email"]'))).toBe(inputClass)
    expect(classesOf(wrapper.get('button[type="submit"]'))).toBe(buttonVariants())
    for (const list of [invitesList(wrapper), accounts(wrapper)]) {
      for (const classes of each(list, 'li')) {
        expect(classes).toBe('flex flex-col gap-2 rounded-lg border border-border p-4')
      }
    }
    for (const classes of each(wrapper, 'li button')) {
      expect(classes).toBe(outline)
    }
    for (const classes of each(wrapper, 'dt')) {
      expect(classes).toBe('font-semibold')
    }
    expect(classesOf(invitesList(wrapper).get('li p'))).toBe('font-semibold wrap-anywhere')
    expect(classesOf(invitesList(wrapper).findAll('li p')[1]!)).toBe(
      'text-sm text-muted-foreground',
    )
    expect(classesOf(accounts(wrapper).get('li p'))).toBe('font-semibold break-words')
    expectNewLook(wrapper)
  })

  it('takes it from the recipes in the dialog of an account', async () => {
    const { wrapper } = await opened({ others: [olive] })

    const dialog = await manage(wrapper, olive.display_name)
    await press(dialog, 'Issue reset link')

    expect(classesOf(dialog.get('h3'))).toBe('title-sub')
    for (const classes of each(dialog, 'dt')) {
      expect(classes).toBe('font-semibold')
    }
    const texts = dialog.findAll('p')
    const hint = texts.find((p) => p.text() === 'A new reset link ends the one that is open.')!
    expect(classesOf(hint)).toBe('text-sm text-muted-foreground')
    for (const label of ['Disable', 'Issue reset link', 'Revoke reset link', 'End sessions']) {
      const button = dialog.findAll('button').find((found) => found.text() === label)!
      expect(classesOf(button)).toBe(outline)
    }
    expectNewLook(wrapper)
  })

  it('takes it from the recipes where password sign-in is off and an action fails', async () => {
    const { wrapper } = await opened({
      others: [olive],
      routes: {
        'GET /api/v1/auth/options': () =>
          Response.json({ password_sign_in: false, passkeys: true, providers: [] }),
        [`DELETE /api/v1/admin/users/${olive.id}/sessions`]: () => problem(500, 'internal_error'),
      },
    })

    const dialog = await manage(wrapper, olive.display_name)
    await press(dialog, 'End sessions')
    await press(question(wrapper), 'End sessions')

    expect(classesOf(dialog.get('[role="alert"]'))).toBe(failed)
    expect(classesOf(dialog.get('a[href="/settings/admin/instance"]'))).toBe(linkClass)
    expectNewLook(wrapper)
  })
})
