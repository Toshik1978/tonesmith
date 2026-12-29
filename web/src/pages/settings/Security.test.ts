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
import { meResponse, problem, problemWithFields, stubApi, type Me } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { daisyClassesIn } from '../../testing/recipeClasses'

// How a user protects their password with an authenticator app. A question comes before what cannot be undone
// (001/FR-056).

type AccountSecurity = components['schemas']['AccountSecurity']
type Responder = (request: Request) => Response | Promise<Response>

const key = 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP'
const qrCode = 'data:image/png;base64,bWFkZS11cA=='
const codes = Array.from({ length: 10 }, (_, index) => `MADE-UPAA-CODE-AAA${index}`)
const newCodes = codes.map((code) => code.replace('MADE', 'NEWB'))

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

const writeText = vi.fn<(text: string) => Promise<void>>()
beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
})

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const noContent = () => new Response(null, { status: 204 })

// opened mounts the application's router view on the Security section, of an account with an authenticator app when left
// says how many recovery codes it has, which the changes of the page switch.
async function opened({
  left,
  me = {},
  removable = false,
  routes = {},
}: {
  left?: number
  me?: Partial<Me>
  // removable is whether the password can be removed, as with a passkey.
  removable?: boolean
  routes?: Record<string, Responder>
} = {}) {
  const authenticator = (count: number) => ({
    added_at: '2026-12-01T08:00:00Z',
    recovery_codes_left: count,
  })
  const security: AccountSecurity = {
    authenticator: left === undefined ? null : authenticator(left),
    passkeys: [],
    passkeys_available: true,
    password_removable: removable,
  }
  // What the server holds of the user, which the removal of the password changes.
  const held: Partial<Me> = { ...me }
  let signedIn = true
  const sent: { request: string; body: string }[] = []
  const answers: Record<string, Responder> = {
    'POST /api/v1/me/authenticator': () => Response.json({ key, qr_code: qrCode }, { status: 201 }),
    'POST /api/v1/me/authenticator/confirm': () => {
      security.authenticator = authenticator(10)

      return Response.json({ codes })
    },
    'POST /api/v1/me/authenticator/recovery-codes': () => {
      security.authenticator = authenticator(10)

      return Response.json({ codes: newCodes })
    },
    'DELETE /api/v1/me/authenticator': () => {
      security.authenticator = null

      return noContent()
    },
    'DELETE /api/v1/me/password': () => {
      security.authenticator = null
      security.password_removable = false
      Object.assign(held, { has_password: false, has_authenticator: false })

      return noContent()
    },
    'POST /api/v1/auth/sign-out': () => {
      signedIn = false

      return noContent()
    },
    ...routes,
  }
  const recorded = Object.entries(answers).map(([request, answer]): [string, Responder] => [
    request,
    async (asked) => {
      sent.push({ request, body: await asked.clone().text() })

      return answer(asked)
    },
  ])
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () =>
      signedIn
        ? meResponse({ is_admin: false, has_authenticator: left !== undefined, ...held })
        : problem(401, 'unauthenticated'),
    'GET /api/v1/me/security': () => Response.json(security),
    'GET /api/v1/me/sessions': () => Response.json([]),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    ...Object.fromEntries(recorded),
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/security')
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

  const button = (name: string) =>
    wrapper
      .findAll('button')
      .find((found) => found.text() === name && !found.element.closest('dialog'))
  const press = async (name: string) => {
    const found = button(name)!
    ;(found.element as HTMLElement).focus()
    await found.trigger('click')
    await flushPromises()
  }
  const dialog = () =>
    wrapper.findAll('dialog[role="alertdialog"]').find((d) => d.find('[data-dialog-box]').exists())
  const answer = async (action: 'confirm' | 'cancel') => {
    await dialog()!.get(`[data-action="${action}"]`).trigger('click')
    await flushPromises()
  }
  const code = () => wrapper.get('input[name="code"]')
  const submit = async (value: string) => {
    await code().setValue(value)
    // As a user sends the form, from within it.
    ;(code().element as HTMLElement).focus()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }
  const shownCodes = () => wrapper.findAll('[data-recovery-codes] li').map((li) => li.text())
  const toasted = () => toasts.items.value.map((toast) => toast.message)
  const requests = () => sent.map(({ request }) => request)
  const loads = () =>
    fetch.mock.calls.filter(([r]) => new URL(r.url).pathname === '/api/v1/me/security').length

  return {
    wrapper,
    router,
    session,
    fetch,
    sent,
    requests,
    loads,
    toasted,
    button,
    press,
    dialog,
    answer,
    code,
    submit,
    shownCodes,
  }
}

type Opened = Awaited<ReturnType<typeof opened>>

const focusedText = () => document.activeElement?.textContent?.trim()

async function setUp(page: Opened) {
  await page.press('Set up an authenticator app')
  await page.submit('123456')
}

describe('Security section', () => {
  it('is listed in the Settings navigation and titled below it', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').text()).toBe('Security')
    expect(wrapper.get('h4').text()).toBe('Authenticator app')
    expect(wrapper.get('nav a[href="/settings/security"]').text()).toBe('Security')
  })

  it('shows the passkeys and the password beside the authenticator app', async () => {
    const { wrapper } = await opened()

    expect(wrapper.findAll('h4').map((heading) => heading.text())).toEqual([
      'Authenticator app',
      'Passkeys',
      'Password',
    ])
  })

  it('says when it could not be loaded, and offers another try', async () => {
    let fail = true
    const { wrapper, press, button } = await opened({
      routes: {
        'GET /api/v1/me/security': () =>
          fail
            ? problem(500, 'internal_error')
            : Response.json({
                authenticator: null,
                passkeys: [],
                passkeys_available: true,
                password_removable: false,
              }),
      },
    })
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'The security of your account could not be loaded.',
    )
    fail = false

    await press('Try again')

    expect(button('Set up an authenticator app')).toBeDefined()
  })

  it('leads to sign in when the session has ended', async () => {
    let asked = false
    const { router, toasted } = await opened({
      routes: {
        'GET /api/v1/me/security': () => {
          asked = true

          return problem(401, 'unauthenticated')
        },
        'GET /api/v1/me': () =>
          asked ? problem(401, 'unauthenticated') : meResponse({ is_admin: false }),
      },
    })

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(toasted()).toEqual(['Your session has ended. Sign in again.'])
  })

  it('sets an app up with the QR code or the key and a code, and shows the recovery codes', async () => {
    const page = await opened()
    const { wrapper, press, submit, sent, shownCodes, code } = page
    expect(wrapper.text()).toContain('ends your other sessions')

    await press('Set up an authenticator app')

    const image = wrapper.get('img')
    expect(image.attributes('src')).toBe(qrCode)
    expect(image.attributes('alt')).toBe('QR code')
    // Scanners need a quiet zone, which the image may not have.
    expect(image.element.parentElement!.className).toContain('bg-white')
    expect(wrapper.get('[data-key]').text().replace(/\s/g, '')).toBe(key)
    expect(code().attributes('autocomplete')).toBe('one-time-code')
    expect(code().attributes('inputmode')).toBe('numeric')
    expect(focusedText()).toBe('Authenticator app')

    await submit(' 123456 ')

    expect(sent.at(-1)).toEqual({
      request: 'POST /api/v1/me/authenticator/confirm',
      body: '{"code":"123456"}',
    })
    expect(shownCodes()).toEqual(codes)
    expect(wrapper.text()).toContain('shown only now')
    expect(wrapper.find('[data-key]').exists()).toBe(false)
    expect(wrapper.find('img').exists()).toBe(false)
    expect(focusedText()).toBe('Your recovery codes')

    await press('I have saved the codes')

    expect(shownCodes()).toEqual([])
    expect(wrapper.html()).not.toContain(codes[0])
    expect(wrapper.text()).toContain('10 recovery codes left')
    expect(focusedText()).toBe('Authenticator app')
    // The state is asked for once when the page opens and once after the change.
    expect(page.loads()).toBe(2)
  })

  it('forgets the key of a setup that is cancelled', async () => {
    const { wrapper, press, button } = await opened()
    await press('Set up an authenticator app')

    await press('Cancel')

    expect(wrapper.find('[data-key]').exists()).toBe(false)
    expect(button('Set up an authenticator app')).toBeDefined()
    expect(focusedText()).toBe('Authenticator app')
  })

  it('takes another code after a wrong one', async () => {
    const { wrapper, press, submit, code } = await opened({
      routes: {
        'POST /api/v1/me/authenticator/confirm': () =>
          problem(422, 'invalid_code', 'The code is not correct.'),
      },
    })
    await press('Set up an authenticator app')

    await submit('000000')

    const field = code()
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).text()).toBe(
      'The code is not correct. If it stays wrong, cancel and set up again for a new key.',
    )
    expect((field.element as HTMLInputElement).value).toBe('')
    expect(document.activeElement).toBe(field.element)
    expect(wrapper.find('[data-key]').exists()).toBe(true)
  })

  it('says at the field what is wrong with a code that is no code, and keeps it', async () => {
    const { wrapper, press, submit, code } = await opened({
      routes: {
        'POST /api/v1/me/authenticator/confirm': () =>
          problemWithFields([{ field: 'code', message: 'must have at most 40 characters' }]),
      },
    })
    await press('Set up an authenticator app')

    await submit('x'.repeat(41))

    const field = code()
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).text()).toBe(
      'must have at most 40 characters',
    )
    expect((field.element as HTMLInputElement).value).toBe('x'.repeat(41))
    expect(document.activeElement).toBe(field.element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('drops a setup that is no longer there', async () => {
    const { wrapper, press, submit, button } = await opened({
      routes: {
        'POST /api/v1/me/authenticator/confirm': () =>
          problem(409, 'no_setup', 'No setup is waiting. Start again.'),
      },
    })
    await press('Set up an authenticator app')

    await submit('000000')

    expect(wrapper.get('[role="alert"]').text()).toBe('No setup is waiting. Start again.')
    expect(wrapper.find('[data-key]').exists()).toBe(false)
    expect(button('Set up an authenticator app')).toBeDefined()
  })

  it('offers no app to a user without a password and says why', async () => {
    const { wrapper, button } = await opened({
      me: { has_password: false, can_sign_in_again: false },
    })

    expect(wrapper.text()).toContain('Your account has no password')
    expect(button('Set up an authenticator app')).toBeUndefined()
  })

  it('says beforehand that a change needs a recent sign-in', async () => {
    const { wrapper } = await opened({ left: 10 })

    expect(wrapper.text()).toContain('Changing this needs a recent sign-in')
    expect(wrapper.text()).toContain('within the last 5 minutes')
  })

  it('tells a user who could not sign in again not to sign out', async () => {
    const { wrapper } = await opened({ left: 10, me: { can_sign_in_again: false } })

    expect(wrapper.text()).toContain('stay signed in and ask an administrator')
    expect(wrapper.text()).toContain('could lock you out')
  })

  it('makes new recovery codes after a question, to copy and to download', async () => {
    const { wrapper, press, answer, dialog, requests, shownCodes } = await opened({ left: 1 })
    expect(wrapper.text()).toContain('1 recovery code left')

    await press('Make new recovery codes')
    expect(dialog()!.text()).toContain('stop working')
    expect(requests()).toEqual([])
    await answer('confirm')
    expect(shownCodes()).toEqual(newCodes)
    expect(focusedText()).toBe('Your recovery codes')

    await press('Copy')
    expect(writeText).toHaveBeenCalledWith(newCodes.join('\n'))
    expect(wrapper.get('[data-copy-status]').text()).toBe('Copied.')
    writeText.mockRejectedValue(new DOMException('denied', 'NotAllowedError'))
    await press('Copy')
    expect(wrapper.get('[data-copy-status]').text()).toContain('could not be copied')

    const saved: Blob[] = []
    const names: string[] = []
    vi.stubGlobal(
      'URL',
      class extends URL {
        static override createObjectURL = (blob: Blob) => `blob:${saved.push(blob)}`
        static override revokeObjectURL = () => undefined
      },
    )
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      names.push(this.download)
    })
    await press('Download')
    expect(names).toEqual(['tonesmith-recovery-codes.txt'])
    expect(await saved[0]!.text()).toBe(`${newCodes.join('\n')}\n`)
  })

  it('asks before the page is left with codes that are not saved', async () => {
    const page = await opened()
    const { router, dialog, answer, shownCodes } = page
    await setUp(page)

    const stayed = router.push('/settings/sessions')
    await flushPromises()
    expect(dialog()!.text()).toContain('not shown again')
    await answer('cancel')
    await stayed
    expect(router.currentRoute.value.name).toBe('security')
    expect(shownCodes()).toEqual(codes)

    const left = router.push('/settings/sessions')
    await flushPromises()
    await answer('confirm')
    await left
    expect(router.currentRoute.value.name).toBe('sessions')
  })

  it('asks before the tab is closed or reloaded with codes that are not saved', async () => {
    const page = await opened()
    const leave = () => {
      const event = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(event)

      return event.defaultPrevented
    }
    expect(leave()).toBe(false)
    await setUp(page)
    expect(leave()).toBe(true)

    await page.press('I have saved the codes')

    expect(leave()).toBe(false)
  })

  it('does not hold back who has signed out', async () => {
    const page = await opened()
    await setUp(page)

    await page.session.signOut()
    await page.router.push({ name: 'sign-in' })
    await flushPromises()

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })

  it('removes the app only after a question', async () => {
    const { press, button, dialog, answer, requests, toasted } = await opened({ left: 10 })

    await press('Remove the authenticator app')
    expect(dialog()!.text()).toContain('recovery codes stop working')
    expect(requests()).toEqual([])
    await answer('confirm')

    expect(requests()).toEqual(['DELETE /api/v1/me/authenticator'])
    expect(button('Set up an authenticator app')).toBeDefined()
    expect(toasted()).toEqual(['The authenticator app is removed.'])
    expect(focusedText()).toBe('Authenticator app')
  })

  const changes = [
    ['Set up an authenticator app', undefined, 'POST /api/v1/me/authenticator', 'Setting up'],
    ['Make new recovery codes', 10, 'POST /api/v1/me/authenticator/recovery-codes', 'Making new'],
    ['Remove the authenticator app', 10, 'DELETE /api/v1/me/authenticator', 'Removing'],
  ] as const

  it.each(changes)(
    '%s leads through a recent sign-in and back',
    async (name, left, request, what) => {
      const page = await opened({
        left,
        routes: { [request]: () => problem(403, 'reconfirmation_required') },
      })
      await page.press(name)
      if (page.dialog()) {
        await page.answer('confirm')
      }
      expect(page.wrapper.get('[role="alert"]').text()).toContain(what)

      await page.press('Sign out and sign in again')

      expect(page.router.currentRoute.value.name).toBe('sign-in')
      expect(page.router.currentRoute.value.query).toEqual({ redirect: '/settings/security' })
    },
  )

  it.each(changes)('%s says why the server refused it', async (name, left, request) => {
    const page = await opened({
      left,
      routes: { [request]: () => problem(400, 'forbidden', 'Not now, says the server.') },
    })
    await page.press(name)
    if (page.dialog()) {
      await page.answer('confirm')
    }

    expect(page.wrapper.get('[role="alert"]').text()).toBe('Not now, says the server.')
    expect(focusedText()).toBe(name)
  })

  it.each(changes)(
    '%s leads to sign in when the session has ended',
    async (name, left, request) => {
      let ended = false
      const page = await opened({
        left,
        routes: {
          [request]: () => {
            ended = true

            return problem(401, 'unauthenticated')
          },
          'GET /api/v1/me': () =>
            ended ? problem(401, 'unauthenticated') : meResponse({ has_authenticator: !!left }),
        },
      })
      await page.press(name)
      if (page.dialog()) {
        await page.answer('confirm')
      }

      expect(page.router.currentRoute.value.name).toBe('sign-in')
    },
  )

  // later answers a request when the test says so, so that the page can be left first.
  function later() {
    let answer: (response: Response) => void = () => {}

    return {
      respond: () => new Promise<Response>((resolve) => (answer = resolve)),
      with: async (response: Response) => {
        answer(response)
        await flushPromises()
      },
    }
  }

  it.each([
    [
      'Set up an authenticator app',
      'POST /api/v1/me/authenticator',
      'Setting up the authenticator app failed. Not now.',
    ],
  ])('tells of a refusal of %s that arrives after leaving', async (name, request, told) => {
    const pending = later()
    const page = await opened({ routes: { [request]: pending.respond } })
    await page.press(name)

    await page.router.push('/settings/sessions')
    await pending.with(problem(400, 'forbidden', 'Not now.'))

    expect(page.toasted()).toEqual([told])
  })

  it.each([
    [
      'New recovery codes are made but not shown, as you left the page.',
      10,
      'POST /api/v1/me/authenticator/recovery-codes',
    ],
    [
      'Your authenticator app is on, but your recovery codes are not shown, as you left the page.',
      undefined,
      'POST /api/v1/me/authenticator/confirm',
    ],
  ])('keeps saying: %s', async (said, left, request) => {
    const pending = later()
    const page = await opened({ left, routes: { [request]: pending.respond } })
    if (left) {
      await page.press('Make new recovery codes')
      await page.answer('confirm')
    } else {
      await setUp(page)
    }

    await page.router.push('/settings/sessions')
    vi.useFakeTimers()
    await pending.with(Response.json({ codes: newCodes }))
    await vi.advanceTimersByTimeAsync(60_000)

    expect(page.toasted()).toEqual([`${said} Make new ones under Security.`])
    expect(page.wrapper.html()).not.toContain(newCodes[0])
    vi.useRealTimers()
  })
})

describe('removing the password on the Security page', () => {
  const lost = 'Your authenticator app and its recovery codes go with it.'
  const nothingToProtect = 'there is nothing that an authenticator app could protect'
  const withPasskey = () => opened({ removable: true, me: { has_passkey: true } })

  it('names the app that was just set up, and drops its codes with it', async () => {
    const page = await withPasskey()
    await setUp(page)
    expect(page.shownCodes()).toEqual(codes)

    await page.press('Remove the password')

    expect(page.dialog()!.text()).toContain(lost)
    await page.answer('confirm')
    expect(page.shownCodes()).toEqual([])
    expect(page.wrapper.html()).not.toContain(codes[0])
    expect(page.wrapper.text()).toContain(nothingToProtect)
  })

  it('drops a setup that waits for its code', async () => {
    const page = await withPasskey()
    await page.press('Set up an authenticator app')

    await page.press('Remove the password')
    expect(page.dialog()!.text()).not.toContain(lost)
    await page.answer('confirm')

    expect(page.wrapper.find('[data-key]').exists()).toBe(false)
    expect(page.button('Turn it on')).toBeUndefined()
    expect(page.wrapper.text()).toContain(nothingToProtect)
  })
})

describe('the Security page while password sign-in is off or not known', () => {
  const options = 'GET /api/v1/auth/options'
  const off = () => Response.json({ password_sign_in: false, passkeys: true, providers: [] })
  const together = 'Your password signs you in only together with a code'

  it('claims no sign-in by password with an app set up', async () => {
    const page = await opened({ left: 5, routes: { [options]: off } })

    expect(page.wrapper.text()).not.toContain(together)
    expect(page.wrapper.text()).toContain('your password signs you in nowhere now')
    await page.press('Remove the authenticator app')
    expect(page.dialog()!.text()).not.toContain('signs in by itself')
  })

  it('says of setting an app up what it protects then', async () => {
    const page = await opened({ routes: { [options]: off } })

    expect(page.wrapper.text()).toContain('when password sign-in is turned on again')
    expect(page.wrapper.text()).not.toContain('no longer signs you in')
  })

  it('offers another try when it cannot be told, and claims nothing', async () => {
    let failing = true
    const page = await opened({
      left: 5,
      routes: { [options]: () => (failing ? problem(500, 'internal_error') : off()) },
    })
    expect(page.wrapper.text()).toContain('Whether password sign-in is on could not be loaded.')
    expect(page.wrapper.text()).not.toContain(together)
    expect(page.wrapper.text()).not.toContain('turned off')

    failing = false
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(page.wrapper.text()).toContain('turned off')
  })

  it('says of new codes what they stand in for, as the password signs in nowhere', async () => {
    const page = await opened({ routes: { [options]: off } })
    await page.press('Set up an authenticator app')
    await page.submit('123456')

    expect(page.wrapper.text()).toContain('When it is turned on again')
    expect(page.wrapper.text()).not.toContain('signs you in together')
  })

  it('says since when an app has been set up', async () => {
    const page = await opened({ left: 5, routes: { [options]: off } })

    expect(page.wrapper.text()).toContain('Your authenticator app has been set up since')
  })

  it('names the password when it cannot be told whether it signs in', async () => {
    const page = await opened({
      left: 5,
      removable: false,
      routes: { [options]: () => problem(500, 'internal_error') },
    })

    expect(page.wrapper.text()).toContain('Your password cannot be removed while')
  })

  it('says that it loads while the options are on their way', async () => {
    const page = await opened({ routes: { [options]: () => new Promise<Response>(() => {}) } })

    expect(page.wrapper.findComponent(LoadingMessage).props('text')).toBe(
      'Loading how your account is protected…',
    )
  })
})

describe('the look of the Security page', () => {
  const drawn = (variant: 'default' | 'outline' | 'ghost') => buttonVariants({ variant }).split(' ')

  it('draws the titles, the hints and the actions of an account with an app', async () => {
    const { wrapper, button } = await opened({ left: 10, removable: true })

    expect(wrapper.get('h3').classes()).toEqual(['title-section'])
    const titles = wrapper.findAll('h4')
    expect(titles).toHaveLength(3)
    for (const title of titles) {
      expect(title.classes()).toEqual(['title-sub'])
    }
    const hints = wrapper.findAll('p').filter((p) => p.text().includes('recent sign-in'))
    expect(hints).not.toHaveLength(0)
    for (const hint of hints) {
      expect(hint.classes()).toEqual(['text-sm', 'text-muted-foreground'])
    }
    for (const name of [
      'Make new recovery codes',
      'Remove the authenticator app',
      'Remove the password',
    ]) {
      expect(button(name)!.classes()).toEqual(drawn('outline'))
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the setup, its refused code and the recovery codes', async () => {
    let refuse = true
    const page = await opened({
      routes: {
        'POST /api/v1/me/authenticator/confirm': () =>
          refuse
            ? problem(422, 'invalid_code', 'The code is not correct.')
            : Response.json({ codes }),
      },
    })
    const { wrapper, button, press, submit, code } = page
    expect(button('Set up an authenticator app')!.classes()).toEqual(drawn('default'))

    await press('Set up an authenticator app')
    await submit('000000')

    expect(wrapper.get('label').classes()).toEqual(['font-semibold'])
    expect(code().classes()).toEqual(inputClass.split(' '))
    expect(wrapper.get(`[id="${code().attributes('aria-describedby')}"]`).classes()).toEqual([
      'text-destructive',
    ])
    expect(button('Turn it on')!.classes()).toEqual(drawn('default'))
    expect(button('Cancel')!.classes()).toEqual(drawn('ghost'))
    expect(daisyClassesIn(wrapper.element)).toEqual([])

    refuse = false
    await submit('123456')

    expect(wrapper.get('h5').classes()).toEqual(['title-sub'])
    expect(button('Copy')!.classes()).toEqual(drawn('outline'))
    expect(button('Download')!.classes()).toEqual(drawn('outline'))
    expect(button('I have saved the codes')!.classes()).toEqual(drawn('default'))
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws a refusal of the authenticator app', async () => {
    const { wrapper, press } = await opened({
      routes: { 'POST /api/v1/me/authenticator': () => problem(500, 'internal') },
    })

    await press('Set up an authenticator app')

    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})
