import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'

enableAutoUnmount(afterEach)

const Notes = defineComponent({ render: () => h('p', 'notes') })

const signedInResponse = () => new Response(null, { status: 204 })

// waiting answers as the service does when it says how long to wait, in seconds.
function waiting(status: number, code: string, seconds: string): Response {
  const response = problem(status, code)
  response.headers.set('retry-after', seconds)

  return response
}

// opened mounts the sign-in page, to which the visitor came from path, with a server that answers signIn.
async function opened(path: string, signIn: () => Response, me?: () => Response) {
  let signedIn = false
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => {
      if (!signedIn) {
        return problem(401, 'unauthenticated')
      }

      return me ? me() : meResponse()
    },
    'POST /api/v1/auth/sign-in': () => {
      const response = signIn()
      signedIn = response.ok

      return response
    },
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  // A page beside the start page, which is where a sign-in leads when there is no page to return to.
  router.addRoute({ path: '/notes', component: Notes })
  await router.push(path)
  const wrapper = mount(
    { render: () => h(RouterView) },
    {
      attachTo: document.body,
      global: {
        plugins: [router],
        provide: { [sessionKey as symbol]: session, [apiKey as symbol]: client },
      },
    },
  )
  await flushPromises()

  const submit = async () => {
    await wrapper.get('input[type="email"]').setValue('user@example.com')
    await wrapper.get('input[type="password"]').setValue('a made-up passphrase')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  return { wrapper, router, session, fetch, submit }
}

describe('signing in', () => {
  it('sends the email and password and leaves for the start page', async () => {
    const { router, session, fetch, submit } = await opened(
      '/',
      () => new Response(null, { status: 204 }),
    )
    expect(router.currentRoute.value.name).toBe('sign-in')

    await submit()

    const sent = fetch.mock.calls
      .map(([request]) => request)
      .find(({ method }) => method === 'POST')!
    expect(await sent.json()).toEqual({
      email: 'user@example.com',
      password: 'a made-up passphrase',
    })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('returns to the page that was asked for, with its query and fragment', async () => {
    const { router, submit } = await opened(
      '/notes?sort=name#top',
      () => new Response(null, { status: 204 }),
    )
    expect(router.currentRoute.value.name).toBe('sign-in')

    await submit()

    expect(router.currentRoute.value.fullPath).toBe('/notes?sort=name#top')
  })

  it('goes to the start page for a return address that leads elsewhere', async () => {
    const { router, submit } = await opened(
      '/sign-in?redirect=//evil.example.com',
      () => new Response(null, { status: 204 }),
    )

    await submit()

    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('shows the refusal in the words of the server and stays', async () => {
    const { wrapper, router, submit } = await opened('/', () =>
      problem(401, 'invalid_credentials', 'The email or password is not correct.'),
    )

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe('The email or password is not correct.')
    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('says that the server did not answer', async () => {
    const { wrapper, submit } = await opened('/', () => {
      throw new TypeError('network down')
    })

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe('The server did not answer. Try again.')
  })

  // Password managers fill and save by these; paste is never in their way.
  it('asks for a labelled email and password that password managers recognise', async () => {
    const { wrapper } = await opened('/sign-in', signedInResponse)

    expect(wrapper.get('h2').text()).toBe('Sign in')
    const email = wrapper.get('input[type="email"]')
    const password = wrapper.get('input[type="password"]')
    expect(wrapper.get(`label[for="${email.attributes('id')}"]`).text()).toContain('Email')
    expect(wrapper.get(`label[for="${password.attributes('id')}"]`).text()).toContain('Password')
    expect(email.attributes('autocomplete')).toBe('username')
    expect(password.attributes('autocomplete')).toBe('current-password')
    expect(email.attributes('required')).toBeDefined()
    expect(password.attributes('maxlength')).toBeUndefined()
  })

  it('clears a refused password and puts the focus back into it', async () => {
    const { wrapper, submit } = await opened('/', () =>
      problem(401, 'invalid_credentials', 'The email or password is not correct.'),
    )

    await submit()

    const password = wrapper.get<HTMLInputElement>('input[type="password"]')
    expect(password.element.value).toBe('')
    expect(document.activeElement).toBe(password.element)
    expect(wrapper.get('button[type="submit"]').attributes('aria-disabled')).toBeUndefined()
    expect(wrapper.get<HTMLInputElement>('input[type="email"]').element.value).toBe(
      'user@example.com',
    )
  })

  it.each([
    [429, 'throttled', '60', 'Too many failed sign-ins. Try again in 1 minute.'],
    [429, 'throttled', '840', 'Too many failed sign-ins. Try again in 14 minutes.'],
    [429, 'throttled', '1', 'Too many failed sign-ins. Try again in 1 second.'],
    [503, 'busy', '10', 'The service is busy right now. Try again in 10 seconds.'],
  ])('says when to try again after %i %s, Retry-After %s', async (status, code, wait, message) => {
    const { wrapper, submit } = await opened('/', () => waiting(status, code, wait))

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe(message)
  })

  it('marks the field the server refuses, and gives it the focus', async () => {
    const { wrapper, submit } = await opened('/', () =>
      problemWithFields([{ field: 'email', message: 'Enter an email address.' }]),
    )

    await submit()

    const email = wrapper.get('input[type="email"]')
    expect(email.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${email.attributes('aria-describedby')}"]`).text()).toBe(
      'Enter an email address.',
    )
    expect(document.activeElement).toBe(email.element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('input[type="password"]').attributes('aria-invalid')).toBeUndefined()
  })

  it('takes no second press while the sign-in runs', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, fetch, submit } = await opened(
      '/',
      () => new Promise<Response>((resolve) => (answer = resolve)) as unknown as Response,
    )

    await submit()
    await submit()

    expect(wrapper.get('button[type="submit"]').attributes('aria-disabled')).toBe('true')
    expect(wrapper.get('input[type="email"]').attributes('readonly')).toBeDefined()
    expect(fetch.mock.calls.filter(([request]) => request.method === 'POST')).toHaveLength(1)
    answer(signedInResponse())
    await flushPromises()
  })

  it('says so when the account cannot be read after signing in, and tries again', async () => {
    let failing = true
    const { wrapper, router, session, submit } = await opened('/', signedInResponse, () =>
      failing ? problem(500, 'internal_error') : meResponse(),
    )

    await submit()

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'You are signed in, but your account could not be loaded.',
    )
    expect(wrapper.get<HTMLInputElement>('input[type="password"]').element.value).toBe('')

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/')
  })
})
