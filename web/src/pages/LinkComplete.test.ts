import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createWebHistory } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import LinkComplete from './LinkComplete.vue'

const token = 'A'.repeat(43)
const password = 'correct horse battery'

interface Options {
  // fragment is the URL fragment the page is opened with; the default is the token.
  fragment?: string
  inspect?: () => Response
  complete?: () => Response
  // signedIn opens the page in a browser where a user is signed in already.
  signedIn?: boolean
  // me answers who is signed in once the link is completed.
  me?: () => Response
}

const openLink = () =>
  Response.json({
    id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
    purpose: 'setup',
    email: 'admin@example.com',
    expires_at: '2026-12-10T00:00:00Z',
  })

enableAutoUnmount(afterEach)

afterEach(() => window.history.replaceState(null, '', '/'))

// opened mounts the link page the way the browser would open it, with the stubbed server answering. The router keeps
// its history in the browser's, so that what the page leaves in the address and the history can be read.
async function opened(options: Options = {}) {
  let signedIn = options.signedIn ?? false
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => {
      if (!signedIn) {
        return problem(401, 'unauthenticated')
      }

      return options.me ? options.me() : meResponse()
    },
    'POST /api/v1/links/inspect': options.inspect ?? openLink,
    'POST /api/v1/links/complete':
      options.complete ??
      (() => {
        signedIn = true

        return new Response(null, { status: 204 })
      }),
  })
  const session = createSession(client)
  window.history.replaceState(null, '', `/link#${options.fragment ?? token}`)
  const router = createAppRouter(createWebHistory(), session)
  await router.push(window.location.pathname + window.location.hash)
  const wrapper = mount(LinkComplete, {
    attachTo: document.body,
    global: {
      plugins: [router],
      provide: { [sessionKey as symbol]: session, [apiKey as symbol]: client },
    },
  })
  await flushPromises()

  return { wrapper, router, session, fetch }
}

type Opened = Awaited<ReturnType<typeof opened>>

// requested lists the requests the page sent, as "METHOD /path".
function requested(fetch: Opened['fetch']) {
  return fetch.mock.calls.map(([r]) => `${r.method} ${new URL(r.url).pathname}`)
}

// requestBody returns the JSON body of the first request the page sent to the path.
async function requestBody(fetch: Opened['fetch'], path: string) {
  const request = fetch.mock.calls.map(([r]) => r).find((r) => new URL(r.url).pathname === path)

  return request ? ((await request.clone().json()) as Record<string, unknown>) : undefined
}

async function fillAndSubmit(wrapper: Opened['wrapper'], name = 'Ada Admin', secret = password) {
  await wrapper.get('input[name="display_name"]').setValue(name)
  await wrapper.get('input[name="password"]').setValue(secret)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

// describedBy returns the texts that describe the field, in the order in which a screen reader says them.
function describedBy(wrapper: Opened['wrapper'], name: string) {
  const ids = wrapper.get(`input[name="${name}"]`).attributes('aria-describedby') ?? ''

  return ids
    .split(' ')
    .filter(Boolean)
    .map((id) => wrapper.get(`[id="${id}"]`).text())
}

const hint = 'At least 12 characters. Common passwords are refused.'

describe('the page of a one-time link', () => {
  it('sends the token of the fragment in the request body only', async () => {
    const { fetch } = await opened()

    expect(await requestBody(fetch, '/api/v1/links/inspect')).toEqual({ token })
    for (const [request] of fetch.mock.calls) {
      expect(request.url).not.toContain(token)
      expect(JSON.stringify([...request.headers])).not.toContain(token)
    }
  })

  it('removes the token from the address bar and the history', async () => {
    const before = window.history.length

    await opened()

    expect(window.location.pathname).toBe('/link')
    expect(window.location.hash).toBe('')
    expect(JSON.stringify(window.history.state)).not.toContain(token)
    expect(window.history).toHaveLength(before)
  })

  it('takes the token of a second link opened in the same tab', async () => {
    const second = 'B'.repeat(43)
    let gone = true
    const { wrapper, router, fetch } = await opened({
      inspect: () => (gone ? problem(410, 'link_gone') : openLink()),
    })

    gone = false
    await router.push(`/link#${second}`)
    await flushPromises()

    expect(window.location.hash).toBe('')
    expect(wrapper.find('form').exists()).toBe(true)
    const sent = fetch.mock.calls.map(([r]) => r).filter((r) => r.url.endsWith('/links/inspect'))
    expect(await sent.at(-1)!.json()).toEqual({ token: second })
  })

  it('asks for a display name and a password, with the rules said beforehand', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h2').text()).toBe('Set up your account')
    const email = wrapper.get<HTMLInputElement>('input[name="email"]')
    expect(email.element.value).toBe('admin@example.com')
    // The address is there for a password manager to save with the password; it cannot be changed.
    expect(email.attributes('autocomplete')).toBe('username')
    expect(email.attributes('readonly')).toBeDefined()
    expect(wrapper.get('input[name="display_name"]').attributes('autocomplete')).toBe('name')
    const field = wrapper.get('input[name="password"]')
    expect(field.attributes('type')).toBe('password')
    expect(field.attributes('autocomplete')).toBe('new-password')
    expect(field.attributes('maxlength')).toBeUndefined()
    expect(describedBy(wrapper, 'password')).toEqual([hint])
    for (const name of ['email', 'display_name', 'password']) {
      const id = wrapper.get(`input[name="${name}"]`).attributes('id')
      expect(wrapper.find(`label[for="${id}"]`).exists()).toBe(true)
    }
  })

  it('creates the account, signs the holder in and opens the start page', async () => {
    const { wrapper, router, session, fetch } = await opened()

    await fillAndSubmit(wrapper)

    expect(await requestBody(fetch, '/api/v1/links/complete')).toEqual({
      token,
      display_name: 'Ada Admin',
      password,
    })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('says so when the account cannot be read afterwards, and tries again', async () => {
    let failing = true
    const { wrapper, router } = await opened({
      me: () => (failing ? problem(500, 'internal_error') : meResponse()),
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('h2').text()).toBe('Your account is ready')
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'You are signed in, but your account could not be loaded.',
    )
    expect(wrapper.find('form').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('home')
  })

  it.each([
    ['an expired, used or unknown link', () => problem(410, 'link_gone')],
    [
      'a token the service does not accept',
      () => problemWithFields([{ field: 'token', message: 'Use at least 43 characters.' }]),
    ],
  ])('gives one message with what to do next for %s', async (_, inspect) => {
    const { wrapper } = await opened({ inspect })

    expect(wrapper.get('h2').text()).toBe('This link cannot be used')
    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('a[href="/sign-in"]').text()).toBe('Go to sign in')
  })

  it('refuses a page opened without a token without asking the service', async () => {
    const { wrapper, fetch } = await opened({ fragment: '' })

    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(requested(fetch)).not.toContain('POST /api/v1/links/inspect')
  })

  it('gives the same message when the link turns out used, with the focus on the heading', async () => {
    const { wrapper } = await opened({ complete: () => problem(410, 'link_gone') })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it.each([
    ['the service fails', () => problem(500, 'internal_error')],
    [
      'the service cannot be reached',
      () => {
        throw new TypeError('network down')
      },
    ],
  ])('offers another check of the link when %s', async (_, failure) => {
    let failing = true
    const { wrapper } = await opened({ inspect: () => (failing ? failure() : openLink()) })

    expect(wrapper.get('h2').text()).toBe('This link could not be checked')
    expect(wrapper.find('form').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('form').exists()).toBe(true)
  })

  it.each([
    ['weak_password', 'password', 'The password is too common; choose another.'],
    ['invalid_display_name', 'display_name', 'Enter a name of 1 to 80 characters.'],
  ])('ties a refusal with %s to its field', async (code, name, detail) => {
    const { wrapper } = await opened({ complete: () => problem(422, code, detail) })

    await fillAndSubmit(wrapper)

    const field = wrapper.get(`input[name="${name}"]`)
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(describedBy(wrapper, name)[0]).toBe(detail)
    expect(document.activeElement).toBe(field.element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    // The rules stay in sight.
    expect(describedBy(wrapper, 'password').at(-1)).toBe(hint)
  })

  it('ties what the request validation refuses to the fields, the first one with the focus', async () => {
    const { wrapper } = await opened({
      complete: () =>
        problemWithFields([
          { field: 'password', message: 'Use at least 12 characters.' },
          { field: 'display_name', message: 'This field is required.' },
        ]),
    })

    await fillAndSubmit(wrapper, '', 'short')

    expect(describedBy(wrapper, 'display_name')).toEqual(['This field is required.'])
    expect(describedBy(wrapper, 'password')).toEqual(['Use at least 12 characters.', hint])
    expect(document.activeElement).toBe(wrapper.get('input[name="display_name"]').element)
  })

  it.each([
    [409, 'email_taken', 'An account with this email already exists.'],
    [500, 'internal_error', 'Something went wrong on the server. Try again.'],
  ])('keeps the form and says so after %i %s', async (status, code, message) => {
    const { wrapper } = await opened({
      complete: () => problem(status, code, status < 500 ? message : 'hidden'),
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toBe(message)
    expect(wrapper.find('form').exists()).toBe(true)
  })

  it('says when to try again when the service is busy', async () => {
    const { wrapper } = await opened({
      complete: () => {
        const response = problem(503, 'busy')
        response.headers.set('retry-after', '10')

        return response
      },
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toBe(
      'The service is busy right now. Try again in 10 seconds.',
    )
  })

  it('leaves a signed-in user signed in, and the link unused', async () => {
    const { wrapper, session, fetch } = await opened({ signedIn: true })

    expect(wrapper.get('h2').text()).toBe('Someone is already signed in')
    expect(wrapper.get('[role="alert"]').text()).toContain('admin@example.com')
    expect(wrapper.get('[role="alert"]').text()).toContain('Sign out first')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('a[href="/"]').text()).toBe('Go to ToneSmith')
    expect(requested(fetch)).toEqual(['GET /api/v1/me'])
    expect(session.isSignedIn.value).toBe(true)
    expect(window.location.hash).toBe('')
  })

  it('says the same when somebody signed in meanwhile, in another tab', async () => {
    const { wrapper } = await opened({ complete: () => problem(409, 'signed_in') })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('h2').text()).toBe('Someone is already signed in')
    expect(wrapper.find('form').exists()).toBe(false)
  })

  const openResetLink = () =>
    Response.json({
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      purpose: 'reset',
      email: 'ada@example.com',
      expires_at: '2026-12-10T00:00:00Z',
    })

  async function setPassword(wrapper: Opened['wrapper'], secret = password) {
    await wrapper.get('input[name="password"]').setValue(secret)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  it('asks only for a new password for a reset link', async () => {
    const { wrapper } = await opened({ inspect: openResetLink })

    expect(wrapper.get('h2').text()).toBe('Choose a new password')
    expect(wrapper.get<HTMLInputElement>('input[name="email"]').element.value).toBe(
      'ada@example.com',
    )
    expect(wrapper.find('input[name="display_name"]').exists()).toBe(false)
    const id = wrapper.get('input[name="password"]').attributes('id')
    expect(wrapper.get(`label[for="${id}"]`).text()).toContain('New password')
    expect(describedBy(wrapper, 'password')).toEqual([hint])
    expect(wrapper.get('button[type="submit"]').text()).toBe('Set password')
  })

  it('sets the new password, signs the holder in and opens the start page', async () => {
    const { wrapper, router, session, fetch } = await opened({ inspect: openResetLink })

    await setPassword(wrapper)

    expect(await requestBody(fetch, '/api/v1/links/complete')).toEqual({ token, password })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('says that the password is set when the account cannot be read afterwards', async () => {
    const { wrapper } = await opened({
      inspect: openResetLink,
      me: () => problem(500, 'internal_error'),
    })

    await setPassword(wrapper)

    expect(wrapper.get('h2').text()).toBe('Your password is set')
  })

  it('ties a refused new password to its field', async () => {
    const detail = 'The password is too common; choose another.'
    const { wrapper } = await opened({
      inspect: openResetLink,
      complete: () => problem(422, 'weak_password', detail),
    })

    await setPassword(wrapper)

    const field = wrapper.get('input[name="password"]')
    expect(describedBy(wrapper, 'password')[0]).toBe(detail)
    expect(document.activeElement).toBe(field.element)
  })
})
