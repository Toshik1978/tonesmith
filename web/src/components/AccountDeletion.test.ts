import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi, type Me } from '../testing/apiStub'
import { daisyClassesIn } from '../testing/recipeClasses'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import AccountDeletion from './AccountDeletion.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'
import { inputClass } from './ui/field'

type Responder = (request: Request) => Response | Promise<Response>

const password = 'the passphrase of the user'

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())
enableAutoUnmount(afterEach)

// opened mounts the deletion section for a signed-in user. The stubbed server ends the session when the account is
// deleted, as the real one does.
async function opened(me: Partial<Me> = {}, routes: Record<string, Responder> = {}) {
  const state = { ended: false }
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () =>
      state.ended ? problem(401, 'unauthenticated') : meResponse({ is_admin: false, ...me }),
    'POST /api/v1/me/delete': () => {
      state.ended = true

      return new Response(null, { status: 204 })
    },
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    ...routes,
  })
  const session = createSession(client)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/account')
  const wrapper = mount(AccountDeletion, {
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

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

async function openDialog(wrapper: Wrapper) {
  await wrapper.get('[data-action="delete-account"]').trigger('click')
  await flushPromises()
}

const input = (wrapper: Wrapper, name: string) =>
  wrapper.get<HTMLInputElement>(`input[name="${name}"]`)

async function submit(wrapper: Wrapper, fields: { confirm?: string; password?: string }) {
  if (fields.password !== undefined) {
    await input(wrapper, 'password').setValue(fields.password)
  }
  if (fields.confirm !== undefined) {
    await input(wrapper, 'confirm').setValue(fields.confirm)
  }
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

async function close(wrapper: Wrapper) {
  await wrapper.get('button[aria-label="Close"]').trigger('click')
  await flushPromises()
}

function deletions(fetch: Awaited<ReturnType<typeof opened>>['fetch']) {
  return Promise.all(
    fetch.mock.calls
      .map(([request]) => request)
      .filter((request) => request.method === 'POST')
      .map((request) => request.clone().json()),
  )
}

function errorOf(wrapper: Wrapper, name: string): string | undefined {
  const field = input(wrapper, name)
  const id = field.attributes('aria-describedby')

  return id ? wrapper.get(`#${id}`).text() : undefined
}

const toasted = (toasts: ReturnType<typeof createToasts>) =>
  toasts.items.value.map((toast) => toast.message)

describe('account deletion', () => {
  it('warns that it cannot be undone and asks nothing until the button is pressed', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h4').text()).toBe('Delete your account')
    expect(wrapper.text()).toContain('cannot be undone')
    expect(wrapper.get('[data-action="delete-account"]').text()).toBe('Delete account')
    expect(wrapper.get('dialog').attributes('open')).toBeUndefined()
    expect(wrapper.find('input').exists()).toBe(false)
  })

  it('asks in a dialog for the password and the word DELETE', async () => {
    const { wrapper } = await opened()

    await openDialog(wrapper)

    expect(wrapper.get('dialog h2').text()).toBe('Delete your account')
    const field = input(wrapper, 'password')
    expect(field.attributes('type')).toBe('password')
    expect(field.attributes('autocomplete')).toBe('current-password')
    expect(wrapper.get(`label[for="${field.attributes('id')}"]`).text()).toContain('Your password')
    const confirm = input(wrapper, 'confirm')
    expect(confirm.attributes('autocomplete')).toBe('off')
    expect(wrapper.get(`label[for="${confirm.attributes('id')}"]`).text()).toContain(
      'Type DELETE to confirm',
    )
  })

  it('deletes the account, leads to the sign-in page and says that the account is gone', async () => {
    const { wrapper, session, router, fetch, toasts } = await opened()
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password })

    expect(await deletions(fetch)).toEqual([{ confirm: 'DELETE', password }])
    expect(session.isSignedIn.value).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
    expect(toasted(toasts)).toEqual(['Your account and its data are deleted. You are signed out.'])
    expect(wrapper.find('input').exists()).toBe(false)
  })

  it('asks a user who has no password for none, and sends none', async () => {
    const { wrapper, fetch } = await opened({ has_password: false })
    await openDialog(wrapper)

    expect(wrapper.find('input[name="password"]').exists()).toBe(false)
    await submit(wrapper, { confirm: 'DELETE' })

    expect(await deletions(fetch)).toEqual([{ confirm: 'DELETE' }])
  })

  it('sends nothing until DELETE is typed, and focuses that field', async () => {
    const { wrapper, fetch } = await opened()
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'delete', password })

    expect(errorOf(wrapper, 'confirm')).toBe('Type DELETE to confirm.')
    expect(input(wrapper, 'confirm').attributes('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(input(wrapper, 'confirm').element)
    expect(await deletions(fetch)).toEqual([])
  })

  it('shows the field errors of the server and focuses the first field', async () => {
    const { wrapper } = await opened(
      {},
      {
        'POST /api/v1/me/delete': () =>
          problemWithFields([{ field: 'password', message: 'Enter your password.' }]),
      },
    )
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password: '' })

    expect(errorOf(wrapper, 'password')).toBe('Enter your password.')
    expect(document.activeElement).toBe(input(wrapper, 'password').element)
  })

  it('says a wrong password at the field, empties it, focuses it and keeps the account', async () => {
    const { wrapper, session } = await opened(
      {},
      {
        'POST /api/v1/me/delete': () =>
          problem(403, 'invalid_credentials', 'The password is not correct.'),
      },
    )
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password: 'wrong' })

    expect(errorOf(wrapper, 'password')).toBe('The password is not correct.')
    expect(input(wrapper, 'password').element.value).toBe('')
    expect(document.activeElement).toBe(input(wrapper, 'password').element)
    expect(session.isSignedIn.value).toBe(true)
  })

  it.each<[string, () => Response, string]>([
    [
      'the last administrator',
      () =>
        problem(
          409,
          'last_admin',
          'This would leave the instance without an active administrator.',
        ),
      'This would leave the instance without an active administrator.',
    ],
    [
      'too many wrong passwords',
      () =>
        new Response(JSON.stringify({ code: 'throttled' }), {
          status: 429,
          headers: { 'retry-after': '60' },
        }),
      'Too many wrong passwords. Try again in 1 minute.',
    ],
    [
      'a busy service',
      () =>
        new Response(JSON.stringify({ code: 'busy' }), {
          status: 503,
          headers: { 'retry-after': '1' },
        }),
      'The service is busy right now. Try again in 1 second.',
    ],
    [
      'a failure of the server',
      () => problem(500, 'internal'),
      'Something went wrong on the server. Try again.',
    ],
  ])('says in the form why %s was refused', async (_, answer, message) => {
    const { wrapper, session } = await opened({}, { 'POST /api/v1/me/delete': answer })
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password })

    expect(wrapper.get('dialog [role="alert"]').text()).toBe(message)
    expect(wrapper.get('dialog').attributes('open')).toBeDefined()
    expect(session.isSignedIn.value).toBe(true)
  })

  it('closes the dialog and leads to sign in when the session has ended', async () => {
    const { wrapper, router, toasts, state } = await opened(
      {},
      { 'POST /api/v1/me/delete': () => problem(401, 'unauthenticated') },
    )
    await openDialog(wrapper)
    state.ended = true

    await submit(wrapper, { confirm: 'DELETE', password })

    expect(wrapper.get('dialog').attributes('open')).toBeUndefined()
    expect(router.currentRoute.value.query).toEqual({ redirect: '/settings/account' })
    expect(toasted(toasts)).toEqual(['Your session has ended. Sign in again.'])
  })

  it('starts over when it is opened again', async () => {
    const { wrapper } = await opened(
      {},
      { 'POST /api/v1/me/delete': () => problem(403, 'invalid_credentials', 'No.') },
    )
    await openDialog(wrapper)
    await submit(wrapper, { confirm: 'DELETE', password: 'wrong' })
    await input(wrapper, 'password').setValue('typed and left')

    await close(wrapper)
    await openDialog(wrapper)

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(errorOf(wrapper, 'password')).toBeUndefined()
    expect(input(wrapper, 'password').element.value).toBe('')
    expect(input(wrapper, 'confirm').element.value).toBe('')
  })

  it('says a refusal in a toast when the dialog was closed meanwhile', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, toasts } = await opened(
      {},
      {
        'POST /api/v1/me/delete': () =>
          new Promise<Response>((resolve) => {
            answer = resolve
          }),
      },
    )
    await openDialog(wrapper)
    await submit(wrapper, { confirm: 'DELETE', password })
    await close(wrapper)

    answer(problem(409, 'last_admin', 'Another administrator is needed first.'))
    await flushPromises()

    expect(toasted(toasts)).toEqual([
      'Deleting your account failed. Another administrator is needed first.',
    ])
  })

  it('says what to do when the sign-in is too old, and forgets it with the dialog', async () => {
    const { wrapper } = await opened(
      { has_password: false, can_sign_in_again: false },
      {
        'POST /api/v1/me/delete': () =>
          problem(403, 'reconfirmation_required', 'Sign in again to delete your account.'),
      },
    )
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE' })

    expect(wrapper.findAll('[role="alert"]').map((alert) => alert.text())).toEqual([
      'Deleting your account needs a recent sign-in, but you could not sign in again now: you have no password, passkey or linked identity that can sign you in. Stay signed in and ask an administrator for a password reset link.',
    ])
    expect(wrapper.find('[data-action="sign-in-again"]').exists()).toBe(false)
    await close(wrapper)
    await openDialog(wrapper)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('closes the dialog before it leads a user who signs in again away', async () => {
    let ended = false
    const { wrapper, router } = await opened(
      {},
      {
        'GET /api/v1/me': () => (ended ? problem(401, 'unauthenticated') : meResponse()),
        'POST /api/v1/me/delete': () => problem(403, 'reconfirmation_required'),
        'POST /api/v1/auth/sign-out': () => {
          ended = true

          return new Response(null, { status: 204 })
        },
      },
    )
    await openDialog(wrapper)
    await submit(wrapper, { confirm: 'DELETE', password })

    await wrapper.get('[data-action="sign-in-again"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('form').exists()).toBe(false)
    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query.redirect).toBe('/settings/account')
  })

  // held answers the deletion only when the test says so.
  function held() {
    let answer: (response: Response) => void = () => {}
    const route = () =>
      new Promise<Response>((resolve) => {
        answer = resolve
      })

    return { route, answer: (response: Response) => answer(response) }
  }

  it('says a refusal in a toast when the page was left meanwhile', async () => {
    const deletion = held()
    const { wrapper, toasts } = await opened({}, { 'POST /api/v1/me/delete': deletion.route })
    await openDialog(wrapper)
    await submit(wrapper, { confirm: 'DELETE', password: 'wrong' })
    wrapper.unmount()

    deletion.answer(problem(403, 'invalid_credentials', 'The password is not correct.'))
    await flushPromises()

    expect(toasted(toasts)).toEqual(['Deleting your account failed. The password is not correct.'])
  })

  it('sends one deletion, however often it is submitted while that runs', async () => {
    const deletion = held()
    const { wrapper, fetch } = await opened({}, { 'POST /api/v1/me/delete': deletion.route })
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password })
    await submit(wrapper, {})

    expect(await deletions(fetch)).toHaveLength(1)
  })

  it('shows the password field when the server asks for a password that the page did not', async () => {
    const { wrapper, session } = await opened(
      { has_password: false, can_sign_in_again: false },
      {
        'POST /api/v1/me/delete': () =>
          problemWithFields([{ field: 'password', message: 'Enter your password.' }]),
      },
    )
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE' })

    expect(errorOf(wrapper, 'password')).toBe('Enter your password.')
    expect(document.activeElement).toBe(input(wrapper, 'password').element)
    expect(session.user.value?.can_sign_in_again).toBe(true)
  })
})

describe('deleting the account while password sign-in is off', () => {
  it('asks for no password and sends none', async () => {
    const { wrapper, fetch } = await opened(
      {},
      {
        'GET /api/v1/auth/options': () =>
          Response.json({ password_sign_in: false, passkeys: true, providers: [] }),
      },
    )
    await openDialog(wrapper)

    expect(wrapper.find('input[name="password"]').exists()).toBe(false)
    await submit(wrapper, { confirm: 'DELETE' })

    const deletion = fetch.mock.calls
      .map(([request]) => request)
      .find((request) => request.method === 'POST')!
    expect(await deletion.clone().json()).toEqual({ confirm: 'DELETE' })
  })
})

describe('the dialog before it is known how the deletion is confirmed', () => {
  const options = 'GET /api/v1/auth/options'
  const offering = (password_sign_in: boolean) =>
    Response.json({ password_sign_in, passkeys: true, providers: [] })

  it('shows neither field nor button while the options are on their way', async () => {
    const { wrapper } = await opened({}, { [options]: () => new Promise<Response>(() => {}) })
    await openDialog(wrapper)

    expect(wrapper.find('input').exists()).toBe(false)
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('offers another try when the options cannot be had', async () => {
    let failing = true
    const { wrapper } = await opened(
      {},
      { [options]: () => (failing ? problem(500, 'internal_error') : offering(true)) },
    )
    await openDialog(wrapper)
    expect(wrapper.text()).toContain('Whether a password is needed could not be loaded.')
    expect(wrapper.find('input').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('input[name="password"]').exists()).toBe(true)
  })

  it('shows the field when password sign-in was turned on since the dialog opened', async () => {
    let on = false
    const { wrapper } = await opened(
      {},
      {
        [options]: () => offering(on),
        'POST /api/v1/me/delete': () =>
          problemWithFields([{ field: 'password', message: 'Enter your password.' }]),
      },
    )
    await openDialog(wrapper)
    expect(wrapper.find('input[name="password"]').exists()).toBe(false)

    on = true
    await submit(wrapper, { confirm: 'DELETE' })

    expect(errorOf(wrapper, 'password')).toBe('Enter your password.')
  })

  it('focuses Try again when the options cannot be read anew after a refusal', async () => {
    let failing = false
    const { wrapper } = await opened(
      {},
      {
        [options]: () => (failing ? problem(500, 'internal_error') : offering(false)),
        'POST /api/v1/me/delete': () =>
          problemWithFields([{ field: 'password', message: 'Enter your password.' }]),
      },
    )
    await openDialog(wrapper)

    failing = true
    await submit(wrapper, { confirm: 'DELETE' })

    expect(document.activeElement).toBe(wrapper.get('[data-action="retry"]').element)
  })
})

describe('account deletion behind a login in front of the service', () => {
  it('asks for DELETE only and says that the next visit starts anew', async () => {
    const { wrapper } = await opened({ external_auth: true, has_password: false })
    await openDialog(wrapper)

    const dialog = wrapper.get('dialog')
    expect(dialog.find('input[name="password"]').exists()).toBe(false)
    expect(dialog.text()).not.toContain('password')
    expect(dialog.text()).not.toContain('sign')
    expect(dialog.text()).toContain('your next visit creates a new, empty account')
  })

  it('does not ask who is signed in afterwards, which would create the account anew', async () => {
    const { wrapper, session, fetch } = await opened(
      { external_auth: true },
      { 'POST /api/v1/me/delete': () => new Response(null, { status: 204 }) },
    )
    const asked = () =>
      fetch.mock.calls.filter(([request]) => request.url.endsWith('/api/v1/me')).length
    const before = asked()
    await openDialog(wrapper)
    await submit(wrapper, { confirm: 'DELETE' })

    expect(await deletions(fetch)).toEqual([{ confirm: 'DELETE' }])
    expect(session.access.value).toBe('deleted')
    expect(asked()).toBe(before)
  })
})

describe('the look of the account deletion', () => {
  const classesOf = (wrapper: Wrapper, text: string) =>
    wrapper
      .findAll('button')
      .find((button) => button.text() === text)!
      .classes()

  it('draws the title, the opener in outline, and in the dialog the fields and actions', async () => {
    const { wrapper } = await opened()

    await openDialog(wrapper)

    expect(wrapper.get('h4').classes()).toEqual(['title-sub'])
    expect(classesOf(wrapper, 'Delete account')).toEqual(
      buttonVariants({ variant: 'outline' }).split(' '),
    )
    expect(classesOf(wrapper, 'Delete my account')).toEqual(
      buttonVariants({ variant: 'destructive' }).split(' '),
    )
    expect(classesOf(wrapper, 'Cancel')).toEqual(buttonVariants({ variant: 'ghost' }).split(' '))
    for (const field of wrapper.findAll('input')) {
      expect(field.classes()).toEqual(inputClass.split(' '))
    }
    for (const label of wrapper.findAll('label')) {
      expect(label.classes()).toEqual(['font-semibold'])
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the refused fields and a refusal that is about no field', async () => {
    let refusals = 0
    const { wrapper } = await opened(
      {},
      {
        'POST /api/v1/me/delete': () =>
          refusals++
            ? problem(500, 'internal')
            : problemWithFields([
                { field: 'password', message: 'is required' },
                { field: 'confirm', message: 'must be DELETE' },
              ]),
      },
    )
    await openDialog(wrapper)

    await submit(wrapper, { confirm: 'DELETE', password: '' })

    for (const name of ['password', 'confirm']) {
      const id = input(wrapper, name).attributes('aria-describedby')
      expect(wrapper.get(`[id="${id}"]`).classes()).toEqual(['text-destructive'])
    }

    await submit(wrapper, {})

    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})
