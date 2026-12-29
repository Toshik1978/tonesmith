import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../../api/client'
import { passwordHint } from '../../api/passwordRules'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, problemWithFields, stubApi, type Me } from '../../testing/apiStub'
import { daisyClassesIn } from '../../testing/recipeClasses'
import Account from './Account.vue'

type Responder = (request: Request) => Response | Promise<Response>

const oldPassword = 'the old passphrase of the user'
const newPassword = 'a brand new passphrase for the user'

// opened mounts the Account section for a signed-in user. The stubbed server answers a change of the name with the
// user as it is then, and knows nobody any more once ended is set.
async function opened(me: Partial<Me> = {}, routes: Record<string, Responder> = {}) {
  const state = { ended: false }
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () =>
      state.ended ? problem(401, 'unauthenticated') : meResponse({ is_admin: false, ...me }),
    'PATCH /api/v1/me': async (request) => {
      const { display_name } = (await request.clone().json()) as { display_name: string }

      return meResponse({ is_admin: false, ...me, display_name: display_name.trim() })
    },
    'PUT /api/v1/me/password': () => new Response(null, { status: 204 }),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    ...routes,
  })
  const session = createSession(client)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/account')
  const wrapper = mount(Account, {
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

  return { wrapper, session, router, fetch, toasts, state }
}

// held answers a request only when the test says so.
function held() {
  let answer: (response: Response) => void = () => {}
  const route = () =>
    new Promise<Response>((resolve) => {
      answer = resolve
    })

  return { route, answer: (response: Response) => answer(response) }
}

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

async function rename(wrapper: Wrapper, name: string) {
  await wrapper.get('input[name="display_name"]').setValue(name)
  await wrapper.get('form[aria-labelledby="name-heading"]').trigger('submit')
  await flushPromises()
}

async function changePassword(wrapper: Wrapper, current: string | null, next: string) {
  if (current !== null) {
    await wrapper.get('input[name="current_password"]').setValue(current)
  }
  await wrapper.get('input[name="new_password"]').setValue(next)
  await wrapper.get('form[aria-labelledby="password-heading"]').trigger('submit')
  await flushPromises()
}

function sent(fetch: Awaited<ReturnType<typeof opened>>['fetch'], method: string) {
  return Promise.all(
    fetch.mock.calls
      .map(([request]) => request)
      .filter((request) => request.method === method)
      .map((request) => request.clone().json()),
  )
}

const input = (wrapper: Wrapper, name: string) =>
  wrapper.get<HTMLInputElement>(`input[name="${name}"]`)

// errorOf returns the message of an input that is marked as refused, found the way assistive technology finds it.
function errorOf(wrapper: Wrapper, name: string): string | undefined {
  const field = input(wrapper, name)
  if (field.attributes('aria-invalid') !== 'true') {
    return undefined
  }

  return wrapper.get(`#${field.attributes('aria-describedby')!.split(' ')[0]}`).text()
}

const toasted = (toasts: ReturnType<typeof createToasts>) =>
  toasts.items.value.map((toast) => toast.message)

enableAutoUnmount(afterEach)

describe('Account section', () => {
  it('is a section of Settings, with the email and the name in a labelled field', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').text()).toBe('Account')
    expect(wrapper.findAll('h4').map((heading) => heading.text())).toEqual([
      'Your name',
      'Change password',
      'Export your data',
      'Delete your account',
    ])
    expect(wrapper.get('dd').text()).toBe('admin@example.com')
    const name = input(wrapper, 'display_name')
    expect(name.element.value).toBe('Ada Admin')
    expect(wrapper.get(`label[for="${name.attributes('id')}"]`).text()).toContain('Display name')
    expect(name.attributes('required')).toBeDefined()
    expect(name.attributes('maxlength')).toBeUndefined()
  })

  it('changes the name, and the session holds what the server answered without asking again', async () => {
    const { wrapper, session, fetch, toasts } = await opened()
    const requests = fetch.mock.calls.length

    await rename(wrapper, '  Ada Lovelace ')

    expect(await sent(fetch, 'PATCH')).toEqual([{ display_name: '  Ada Lovelace ' }])
    expect(fetch.mock.calls).toHaveLength(requests + 1)
    expect(session.user.value?.display_name).toBe('Ada Lovelace')
    expect(input(wrapper, 'display_name').element.value).toBe('Ada Lovelace')
    expect(toasted(toasts)).toEqual(['Your name is changed.'])
  })

  it.each<[string, () => Response, string]>([
    [
      'the request validation',
      () => problemWithFields([{ field: 'display_name', message: 'display_name is too long' }]),
      'display_name is too long',
    ],
    [
      'the name rule',
      () => problem(422, 'invalid_display_name', 'Enter a name without control characters.'),
      'Enter a name without control characters.',
    ],
  ])('shows a refusal of %s at the name and focuses it', async (_, answer, message) => {
    const { wrapper } = await opened({}, { 'PATCH /api/v1/me': answer })

    await rename(wrapper, 'x')

    expect(errorOf(wrapper, 'display_name')).toBe(message)
    expect(document.activeElement).toBe(input(wrapper, 'display_name').element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it.each<[string, () => Response, string]>([
    [
      'a busy service',
      () =>
        new Response(JSON.stringify({ code: 'busy' }), {
          status: 503,
          headers: { 'retry-after': '5' },
        }),
      'The service is busy right now. Try again in 5 seconds.',
    ],
    [
      'a failure of the server',
      () => problem(500, 'internal'),
      'Something went wrong on the server. Try again.',
    ],
    [
      'a page of another user',
      () => problem(409, 'other_user_signed_in', 'Another user is signed in.'),
      'Another user is signed in.',
    ],
  ])('says in the name form why %s changed nothing', async (_, answer, message) => {
    const { wrapper, session } = await opened({}, { 'PATCH /api/v1/me': answer })

    await rename(wrapper, 'Ada Lovelace')

    expect(wrapper.get('form[aria-labelledby="name-heading"] [role="alert"]').text()).toBe(message)
    expect(session.user.value?.display_name).toBe('Ada Admin')
  })

  it('says so when the server does not answer', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PATCH /api/v1/me': () => {
          throw new TypeError('network down')
        },
      },
    )

    await rename(wrapper, 'Ada Lovelace')

    expect(wrapper.get('[role="alert"]').text()).toBe('The server did not answer. Try again.')
  })

  it.each(['name', 'password'])(
    'leads to sign in when the session ended before the %s is saved',
    async (form) => {
      const ended = () => problem(401, 'unauthenticated')
      const { wrapper, router, toasts, state } = await opened(
        {},
        { 'PATCH /api/v1/me': ended, 'PUT /api/v1/me/password': ended },
      )
      state.ended = true

      if (form === 'name') {
        await rename(wrapper, 'Ada Lovelace')
      } else {
        await changePassword(wrapper, oldPassword, newPassword)
      }

      expect(router.currentRoute.value.name).toBe('sign-in')
      expect(router.currentRoute.value.query).toEqual({ redirect: '/settings/account' })
      expect(toasted(toasts)).toEqual(['Your session has ended. Sign in again.'])
    },
  )

  it('changes the password with the current one, then clears both fields', async () => {
    const { wrapper, fetch, toasts } = await opened()

    const current = input(wrapper, 'current_password')
    expect(current.attributes('type')).toBe('password')
    expect(current.attributes('autocomplete')).toBe('current-password')
    const next = input(wrapper, 'new_password')
    expect(next.attributes('autocomplete')).toBe('new-password')
    expect(wrapper.get(`#${next.attributes('aria-describedby')}`).text()).toBe(passwordHint)
    // A password manager saves the new password with the address.
    expect(input(wrapper, 'email').attributes('autocomplete')).toBe('username')
    expect(input(wrapper, 'email').element.value).toBe('admin@example.com')

    await changePassword(wrapper, oldPassword, newPassword)

    expect(await sent(fetch, 'PUT')).toEqual([
      { current_password: oldPassword, new_password: newPassword },
    ])
    expect(current.element.value).toBe('')
    expect(next.element.value).toBe('')
    expect(toasted(toasts)).toEqual([
      'Your password is changed. Your other sessions are signed out.',
    ])
  })

  it('says a wrong current password at its field, empties it and focuses it', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PUT /api/v1/me/password': () =>
          problem(403, 'invalid_credentials', 'The password is not correct.'),
      },
    )

    await changePassword(wrapper, 'wrong', newPassword)

    expect(errorOf(wrapper, 'current_password')).toBe('The password is not correct.')
    expect(errorOf(wrapper, 'new_password')).toBeUndefined()
    expect(input(wrapper, 'current_password').element.value).toBe('')
    expect(document.activeElement).toBe(input(wrapper, 'current_password').element)
  })

  it('says why a password is weak at the new password and focuses it', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PUT /api/v1/me/password': () =>
          problem(422, 'weak_password', 'The password is too common; choose another.'),
      },
    )

    await changePassword(wrapper, oldPassword, 'password1234')

    expect(errorOf(wrapper, 'new_password')).toBe('The password is too common; choose another.')
    expect(errorOf(wrapper, 'current_password')).toBeUndefined()
    expect(document.activeElement).toBe(input(wrapper, 'new_password').element)
  })

  it('shows the field errors of the request validation and focuses the first field', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PUT /api/v1/me/password': () =>
          problemWithFields([
            { field: 'new_password', message: 'new_password is too short' },
            { field: 'current_password', message: 'Enter your current password.' },
          ]),
      },
    )

    await changePassword(wrapper, '', 'short')

    expect(errorOf(wrapper, 'current_password')).toBe('Enter your current password.')
    expect(errorOf(wrapper, 'new_password')).toBe('new_password is too short')
    expect(document.activeElement).toBe(input(wrapper, 'current_password').element)
  })

  it('says how long to wait after too many wrong passwords', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PUT /api/v1/me/password': () =>
          new Response(JSON.stringify({ code: 'throttled' }), {
            status: 429,
            headers: { 'retry-after': '90' },
          }),
      },
    )

    await changePassword(wrapper, oldPassword, newPassword)

    expect(wrapper.get('form[aria-labelledby="password-heading"] [role="alert"]').text()).toBe(
      'Too many wrong passwords. Try again in 2 minutes.',
    )
  })

  it('asks a user who has no password for none, and for it once one is set', async () => {
    const { wrapper, fetch, toasts, session } = await opened({
      has_password: false,
      can_sign_in_again: false,
    })
    expect(wrapper.get('#password-heading').text()).toBe('Set a password')
    expect(wrapper.get('form[aria-labelledby="password-heading"] button').text()).toBe(
      'Set password',
    )
    expect(wrapper.find('input[name="current_password"]').exists()).toBe(false)

    await changePassword(wrapper, null, newPassword)

    expect(await sent(fetch, 'PUT')).toEqual([{ new_password: newPassword }])
    expect(wrapper.find('input[name="current_password"]').exists()).toBe(true)
    expect(wrapper.get('#password-heading').text()).toBe('Change password')
    // A password is a way to sign in, also for whoever had none before.
    expect(session.user.value?.can_sign_in_again).toBe(true)
    expect(toasted(toasts)).toEqual(['Your password is set. Your other sessions are signed out.'])
  })

  it('shows the current password field when the server asks for a password that the page did not', async () => {
    const { wrapper } = await opened(
      { has_password: false },
      {
        'PUT /api/v1/me/password': () =>
          problemWithFields([
            { field: 'current_password', message: 'Enter your current password.' },
          ]),
      },
    )

    await changePassword(wrapper, null, newPassword)

    expect(errorOf(wrapper, 'current_password')).toBe('Enter your current password.')
    expect(document.activeElement).toBe(input(wrapper, 'current_password').element)
  })

  it('says what to do when the sign-in is too old for a first password', async () => {
    const { wrapper } = await opened(
      { has_password: false, can_sign_in_again: false },
      {
        'PUT /api/v1/me/password': () =>
          problem(403, 'reconfirmation_required', 'Sign in again to set a password.'),
      },
    )

    await changePassword(wrapper, null, newPassword)

    const form = wrapper.get('form[aria-labelledby="password-heading"]')
    expect(form.findAll('[role="alert"]').map((alert) => alert.text())).toEqual([
      'Setting a first password needs a recent sign-in, but you could not sign in again now: you have no password, passkey or linked identity that can sign you in. Stay signed in and ask an administrator for a password reset link.',
    ])
    // A user who could not come back is not offered a sign-out.
    expect(form.find('[data-action="sign-in-again"]').exists()).toBe(false)
  })

  it('takes nothing of its answer for another user who is signed in by then', async () => {
    const change = held()
    let other = false
    const { wrapper, session } = await opened(
      {},
      {
        'GET /api/v1/me': () =>
          meResponse(
            other ? { id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa', has_password: false } : {},
          ),
        'PUT /api/v1/me/password': change.route,
      },
    )
    await changePassword(wrapper, oldPassword, newPassword)
    other = true
    await session.refresh()

    change.answer(new Response(null, { status: 204 }))
    await flushPromises()

    expect(session.user.value?.has_password).toBe(false)
  })

  it('sends one password change, however often it is submitted while that runs', async () => {
    const change = held()
    const { wrapper, fetch } = await opened({}, { 'PUT /api/v1/me/password': change.route })

    await changePassword(wrapper, oldPassword, newPassword)
    await wrapper.get('form[aria-labelledby="password-heading"]').trigger('submit')
    await flushPromises()

    expect(await sent(fetch, 'PUT')).toHaveLength(1)
  })

  it.each([
    ['PATCH', 'display_name', 'current_password'],
    ['PUT', 'current_password', 'display_name'],
  ])(
    'leaves the focus in the other form when a %s is refused after the user moved on',
    async (method, refused, elsewhere) => {
      const request = held()
      const path = method === 'PATCH' ? '/api/v1/me' : '/api/v1/me/password'
      const { wrapper } = await opened({}, { [`${method} ${path}`]: request.route })
      if (method === 'PATCH') {
        await rename(wrapper, 'x')
      } else {
        await changePassword(wrapper, 'wrong', newPassword)
      }
      input(wrapper, elsewhere).element.focus()

      request.answer(problemWithFields([{ field: refused, message: 'Refused.' }]))
      await flushPromises()

      expect(errorOf(wrapper, refused)).toBe('Refused.')
      expect(document.activeElement).toBe(input(wrapper, elsewhere).element)
    },
  )

  it.each([
    ['PATCH', '/api/v1/me', 'Changing your name failed.'],
    ['PUT', '/api/v1/me/password', 'Changing your password failed.'],
  ])(
    'says a refused %s in a toast when the page was left meanwhile',
    async (method, path, failed) => {
      const request = held()
      const { wrapper, toasts } = await opened({}, { [`${method} ${path}`]: request.route })
      if (method === 'PATCH') {
        await rename(wrapper, 'x')
      } else {
        await changePassword(wrapper, oldPassword, newPassword)
      }
      wrapper.unmount()

      request.answer(problem(500, 'internal'))
      await flushPromises()

      expect(toasted(toasts)).toEqual([`${failed} Something went wrong on the server. Try again.`])
    },
  )
})

const passwordOff = () => Response.json({ password_sign_in: false, passkeys: true, providers: [] })

describe('the password while password sign-in is off', () => {
  it.each([true, false])('is neither set nor changed (has one: %s)', async (has_password) => {
    const { wrapper } = await opened({ has_password }, { 'GET /api/v1/auth/options': passwordOff })

    expect(wrapper.find('input[name="new_password"]').exists()).toBe(false)
    expect(wrapper.find('input[name="current_password"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Password sign-in is turned off on this instance')
  })

  it('takes the form away when the server says that it was turned off', async () => {
    let on = true
    const { wrapper } = await opened(
      {},
      {
        'GET /api/v1/auth/options': () =>
          Response.json({ password_sign_in: on, passkeys: true, providers: [] }),
        'PUT /api/v1/me/password': () =>
          problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
      },
    )

    on = false
    await changePassword(wrapper, oldPassword, newPassword)

    expect(wrapper.find('input[name="new_password"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Password sign-in is turned off on this instance')
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })
})

describe('the password form before it is known whether password sign-in is on', () => {
  const options = 'GET /api/v1/auth/options'

  it('is not shown while the options are on their way', async () => {
    const { wrapper } = await opened({}, { [options]: () => new Promise<Response>(() => {}) })

    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })

  it('gives way to another try when the options cannot be had', async () => {
    let failing = true
    const { wrapper } = await opened(
      {},
      {
        [options]: () =>
          failing
            ? problem(500, 'internal_error')
            : Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
      },
    )
    expect(wrapper.text()).toContain('The password settings could not be loaded.')
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })
})

describe('Account section behind a login in front of the service', () => {
  it('says nothing of a password, and does not ask for the ways to sign in', async () => {
    const { wrapper, fetch } = await opened({ external_auth: true })

    expect(wrapper.find('form[aria-labelledby="password-heading"]').exists()).toBe(false)
    expect(wrapper.text().toLowerCase()).not.toContain('password')
    expect(wrapper.find('form[aria-labelledby="name-heading"]').exists()).toBe(true)
    expect(fetch.mock.calls.some(([request]) => request.url.includes('/auth/'))).toBe(false)
  })
})

describe('the look of the account page', () => {
  it('draws the titles, the facts, the fields and the actions', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').classes()).toEqual(['title-section'])
    for (const heading of wrapper.findAll('h4')) {
      expect(heading.classes()).toEqual(['title-sub'])
    }
    expect(wrapper.get('dt').classes()).toEqual(['font-semibold'])
    expect(wrapper.get('[data-hint]').classes()).toEqual(['text-sm', 'text-muted-foreground'])
    for (const field of wrapper.findAll('input:not([hidden])')) {
      expect(field.classes()).toEqual(inputClass.split(' '))
    }
    for (const label of wrapper.findAll('label')) {
      expect(label.classes()).toEqual(['font-semibold'])
    }
    for (const button of wrapper.findAll('button[type="submit"]')) {
      expect(button.classes()).toEqual(buttonVariants().split(' '))
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the refused fields and the refusals that are about no field', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PATCH /api/v1/me': () => problem(500, 'internal'),
        'PUT /api/v1/me/password': () =>
          problemWithFields([
            { field: 'current_password', message: 'is required' },
            { field: 'new_password', message: 'is required' },
          ]),
      },
    )

    await rename(wrapper, 'Ada Lovelace')
    await changePassword(wrapper, '', '')

    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    for (const name of ['current_password', 'new_password']) {
      const id = input(wrapper, name).attributes('aria-describedby')!.split(' ')[0]
      expect(wrapper.get(`[id="${id}"]`).classes()).toEqual(['text-destructive'])
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the refused name and the refusal of the password form', async () => {
    const { wrapper } = await opened(
      {},
      {
        'PATCH /api/v1/me': () =>
          problemWithFields([{ field: 'display_name', message: 'is too long' }]),
        'PUT /api/v1/me/password': () => problem(500, 'internal'),
      },
    )

    await rename(wrapper, 'Ada Lovelace')
    await changePassword(wrapper, oldPassword, newPassword)

    const id = input(wrapper, 'display_name').attributes('aria-describedby')
    expect(wrapper.get(`[id="${id}"]`).classes()).toEqual(['text-destructive'])
    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
  })
})
