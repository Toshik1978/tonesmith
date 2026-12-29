import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import CodeStep from './CodeStep.vue'
import { daisyClassesIn } from '../testing/recipeClasses'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'
import { inputClass } from './ui/field'

enableAutoUnmount(afterEach)

const accepted = (used: boolean, left: number) => () =>
  Response.json({ recovery_code_used: used, recovery_codes_left: left })

// opened mounts the step with the stubbed server answering the code.
async function opened(code: () => Response | Promise<Response> = accepted(false, 8)) {
  // The server knows the user once it has accepted a code.
  let signedIn = false
  const { client, fetch } = stubApi({
    'POST /api/v1/auth/sign-in/code': async () => {
      const response = await code()
      signedIn = response.ok

      return response
    },
    'GET /api/v1/me': () => (signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'POST /api/v1/auth/sign-out': () => new Response(null, { status: 204 }),
  })
  const session = createSession(client)
  await session.ensureLoaded()
  fetch.mockClear()
  const toasts = createToasts()
  const wrapper = mount(CodeStep, {
    attachTo: document.body,
    global: {
      provide: {
        [apiKey as symbol]: client,
        [sessionKey as symbol]: session,
        [toastsKey as symbol]: toasts,
      },
    },
  })
  await flushPromises()

  return { wrapper, fetch, toasts, session }
}

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

async function send(wrapper: Wrapper, code: string) {
  await wrapper.get('input[name="code"]').setValue(code)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

const input = (wrapper: Wrapper) => wrapper.get('input[name="code"]').element as HTMLInputElement

describe('code step', () => {
  it('asks for one labelled code that takes a code of the app or a recovery code', async () => {
    const { wrapper } = await opened()

    const field = wrapper.get('input[name="code"]')
    expect(wrapper.get(`label[for="${field.attributes('id')}"]`).text()).toContain('Code')
    expect(field.attributes('autocomplete')).toBe('one-time-code')
    // A recovery code has letters, so no keyboard of digits only.
    expect(field.attributes('inputmode')).toBeUndefined()
    expect(wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).text()).toContain(
      'recovery codes',
    )
    expect(document.activeElement).toBe(field.element)
  })

  it('sends the code and is done when a code of the app is accepted', async () => {
    const { wrapper, fetch } = await opened()

    await send(wrapper, ' 123456 ')

    expect(await fetch.mock.calls[0]?.[0].json()).toEqual({ code: '123456' })
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it('says how many recovery codes are left before going on', async () => {
    const { wrapper } = await opened(accepted(true, 7))

    await send(wrapper, 'ABCD-EFGH')

    expect(wrapper.emitted('done')).toBeUndefined()
    expect(wrapper.find('input').exists()).toBe(false)
    expect(wrapper.text()).toContain('7 recovery codes left')
    const button = wrapper.get('button')
    expect(document.activeElement).toBe(button.element)
    expect(wrapper.get(`[id="${button.attributes('aria-describedby')}"]`).text()).toContain(
      'recovery code',
    )
    await button.trigger('click')
    await button.trigger('click')
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it.each([
    [1, '1 recovery code left'],
    [0, 'no recovery codes left'],
  ])('words %i left recovery codes', async (left, words) => {
    const { wrapper } = await opened(accepted(true, left))

    await send(wrapper, 'ABCD-EFGH')

    expect(wrapper.text()).toContain(words)
  })

  it('clears and focuses the field after a wrong code, in the words of the server', async () => {
    const { wrapper } = await opened(() => problem(401, 'invalid_code', 'The code is not right.'))

    await send(wrapper, '000000')

    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toBe('The code is not right.')
    expect(input(wrapper).value).toBe('')
    expect(document.activeElement).toBe(input(wrapper))
    expect(input(wrapper).getAttribute('aria-invalid')).toBe('true')
    expect(input(wrapper).getAttribute('aria-describedby')).toContain(alert.attributes('id'))
    expect(wrapper.emitted('done')).toBeUndefined()
  })

  it('says when to try again when it is throttled', async () => {
    const { wrapper } = await opened(() => {
      const response = problem(429, 'throttled')
      response.headers.set('retry-after', '90')

      return response
    })

    await send(wrapper, '000000')

    expect(wrapper.get('[role="alert"]').text()).toBe(
      'Too many failed sign-ins. Try again in 2 minutes.',
    )
  })

  it('has the message of a refused code below the field', async () => {
    const { wrapper } = await opened(() => problem(401, 'invalid_code', 'The code is not right.'))

    await send(wrapper, '000000')

    const alert = wrapper.get('[role="alert"]')
    expect(alert.attributes('data-field-error')).toBeDefined()
    expect(input(wrapper).nextElementSibling).toBe(alert.element)
  })

  it('does not mark the field when the refusal is not about the code', async () => {
    const { wrapper } = await opened(() => problem(500, 'internal_error'))

    await send(wrapper, '000000')

    expect(wrapper.get('[role="alert"]').attributes('data-form-error')).toBeDefined()
    expect(input(wrapper).getAttribute('aria-invalid')).toBeNull()
  })

  it('shows the message of a malformed code', async () => {
    const { wrapper } = await opened(() =>
      problemWithFields([{ field: 'code', message: 'must have at most 40 characters' }]),
    )

    await send(wrapper, 'x'.repeat(41))

    expect(wrapper.get('[role="alert"]').text()).toBe('must have at most 40 characters')
  })

  it('tells the page, in the words of the server, when the started sign-in is over', async () => {
    const { wrapper } = await opened(() => problem(401, 'sign_in_expired', 'The sign-in is over.'))

    await send(wrapper, '123456')

    expect(wrapper.emitted('expired')).toEqual([['The sign-in is over.']])
  })

  it('sends one request while one is pending, and none once a code was accepted', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, fetch } = await opened(
      () => new Promise<Response>((resolve) => (answer = resolve)),
    )

    await wrapper.get('input[name="code"]').setValue('123456')
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    answer(accepted(false, 8)())
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(fetch).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it('knows who is signed in while it says how many recovery codes are left', async () => {
    const { wrapper, session } = await opened(accepted(true, 7))

    await send(wrapper, 'ABCD-EFGH')

    expect(session.isSignedIn.value).toBe(true)
    expect(wrapper.text()).toContain('7 recovery codes left')
    expect(wrapper.emitted('done')).toBeUndefined()
  })

  it('ends the notice when the user signs out from it', async () => {
    const { wrapper, session } = await opened(accepted(true, 7))
    await send(wrapper, 'ABCD-EFGH')

    await session.signOut()
    await flushPromises()

    expect(wrapper.emitted('expired')).toEqual([['You are signed out.']])
  })

  it.each([
    ['a code of the app', false],
    ['a recovery code', true],
  ])('knows who is signed in when %s is accepted after the page was left', async (_, used) => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, session } = await opened(
      () => new Promise<Response>((resolve) => (answer = resolve)),
    )

    await send(wrapper, '123456')
    wrapper.unmount()
    answer(accepted(used, 7)())
    await flushPromises()

    expect(session.isSignedIn.value).toBe(true)
  })

  it('tells of a refusal that arrives after the page was left', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, toasts } = await opened(
      () => new Promise<Response>((resolve) => (answer = resolve)),
    )

    await send(wrapper, '000000')
    wrapper.unmount()
    answer(problem(401, 'invalid_code', 'The code is not right.'))
    await flushPromises()

    expect(toasts.items.value.map((toast) => toast.message)).toEqual([
      'Signing in failed. The code is not right.',
    ])
  })
})

describe('code step while password sign-in is off', () => {
  it('ends the step and says that the password is off', async () => {
    const { wrapper } = await opened(() =>
      problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
    )

    await send(wrapper, '123456')

    expect(wrapper.emitted('expired')).toEqual([['Password sign-in is turned off.', true]])
  })
})

describe('the look of the code step', () => {
  const classes = (wrapper: Wrapper, selector: string) => wrapper.get(selector).classes()

  it('draws the field, its label and hint and the main action', async () => {
    const { wrapper } = await opened()

    expect(classes(wrapper, 'input')).toEqual(inputClass.split(' '))
    expect(classes(wrapper, 'label')).toEqual(['font-semibold'])
    expect(classes(wrapper, 'label span')).toEqual(['font-normal'])
    expect(classes(wrapper, '[data-hint]')).toEqual(['text-sm', 'text-muted-foreground'])
    expect(classes(wrapper, 'button')).toEqual(buttonVariants().split(' '))
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws a refused code in destructive', async () => {
    const { wrapper } = await opened(() => problem(401, 'invalid_code', 'The code is not right.'))

    await send(wrapper, '000000')

    expect(classes(wrapper, '[data-field-error]')).toEqual(['text-destructive'])
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws a failure of the form as a destructive alert', async () => {
    const { wrapper } = await opened(() => problem(500, 'internal_error'))

    await send(wrapper, '000000')

    expect(classes(wrapper, '[data-form-error]')).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the note about a recovery code as an info alert, with the main action', async () => {
    const { wrapper } = await opened(accepted(true, 7))

    await send(wrapper, 'ABCD-EFGH')

    expect(classes(wrapper, 'p')).toEqual(alertVariants({ variant: 'info' }).split(' '))
    expect(classes(wrapper, 'button')).toEqual(buttonVariants().split(' '))
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})
