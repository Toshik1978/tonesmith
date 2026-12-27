import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../../api/client'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, stubApi, type Me } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { removeWebAuthn, stubWebAuthn } from '../../testing/webauthn'
import PasswordRemoval from './PasswordRemoval.vue'

// How a user with a passkey removes their password. A question comes before what cannot be undone (001/FR-056).

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

enableAutoUnmount(afterEach)
afterEach(removeWebAuthn)

async function opened({
  removable = true,
  available = true,
  authenticator = false,
  me = {},
  remove,
}: {
  removable?: boolean
  available?: boolean
  authenticator?: boolean
  me?: Partial<Me>
  remove?: () => Response | Promise<Response>
} = {}) {
  let removed = false
  let signedIn = true
  const deletions = vi.fn()
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      signedIn
        ? meResponse({
            has_passkey: true,
            has_authenticator: authenticator && !removed,
            has_password: !removed,
            ...me,
          })
        : problem(401, 'unauthenticated'),
    'DELETE /api/v1/me/password': () => {
      deletions()
      if (remove) {
        return remove()
      }
      removed = true

      return new Response(null, { status: 204 })
    },
  })
  const session = createSession(client)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/security')
  const toasts = createToasts()
  const reload = vi.fn(async () => {})
  const wrapper = mount(PasswordRemoval, {
    attachTo: document.body,
    props: { removable, available, authenticator, reload },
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

  const button = () => wrapper.find('[data-action="remove-password"]')
  const dialog = () => wrapper.get('dialog[role="alertdialog"]')
  const press = async () => {
    ;(button().element as HTMLElement).focus()
    await button().trigger('click')
    await flushPromises()
  }
  const answer = async (action: 'confirm' | 'cancel') => {
    await dialog().get(`[data-action="${action}"]`).trigger('click')
    await flushPromises()
  }
  const toasted = () => toasts.items.value.map((toast) => toast.message)

  const end = () => {
    signedIn = false
  }

  return {
    wrapper,
    router,
    session,
    reload,
    deletions,
    button,
    dialog,
    press,
    answer,
    toasted,
    end,
  }
}

describe('removing the password', () => {
  it('asks first and names what goes with it', async () => {
    stubWebAuthn()
    const page = await opened({ authenticator: true })
    expect(page.wrapper.get('h4').text()).toBe('Password')
    expect(page.wrapper.text()).toContain('needs a recent sign-in')

    await page.press()

    expect(page.dialog().get('h2').text()).toBe('Remove your password?')
    expect(page.dialog().text()).toContain(
      'Your authenticator app and its recovery codes go with it.',
    )
    expect(page.dialog().text()).toContain('Your other sessions end.')
    await page.answer('cancel')
    expect(page.deletions).not.toHaveBeenCalled()
  })

  it('removes it, and the page knows that the account has none', async () => {
    stubWebAuthn()
    const page = await opened()

    await page.press()
    expect(page.dialog().text()).not.toContain('authenticator')
    await page.answer('confirm')

    expect(page.deletions).toHaveBeenCalledTimes(1)
    expect(page.session.user.value?.has_password).toBe(false)
    expect(page.reload).toHaveBeenCalledTimes(1)
    expect(page.toasted()).toEqual(['Your password is removed.'])
    expect(page.wrapper.text()).toContain('Your account has no password.')
    expect(page.button().exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h4').element)
  })

  it('warns where this browser could not sign in afterwards', async () => {
    const page = await opened()

    await page.press()

    expect(page.dialog().text()).toContain('This browser cannot use passkeys')
  })

  it.each([
    [{ removable: false }, 'Your password is your only way to sign in'],
    [{ available: false }, 'This instance cannot use passkeys'],
    [{ me: { has_password: false } }, 'Your account has no password.'],
  ])('offers nothing where it is not to be done: %j', async (options, says) => {
    stubWebAuthn()
    const page = await opened(options)

    expect(page.wrapper.text()).toContain(says)
    expect(page.button().exists()).toBe(false)
  })

  it('offers to sign in again when the sign-in is too old', async () => {
    stubWebAuthn()
    const page = await opened({ remove: () => problem(403, 'reconfirmation_required') })

    await page.press()
    await page.answer('confirm')

    expect(page.wrapper.text()).toContain('Removing the password needs a recent sign-in.')
  })

  it('leads to sign in when the session has ended', async () => {
    stubWebAuthn()
    const page = await opened({ remove: () => problem(401, 'unauthenticated') })
    await page.press()
    page.end()

    await page.answer('confirm')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
    expect(page.toasted()).toEqual(['Your session has ended. Sign in again.'])
  })

  it('shows the refusal of the server and asks how the account stands', async () => {
    stubWebAuthn()
    const page = await opened({
      remove: () => problem(409, 'last_sign_in_method', 'This is your last way to sign in.'),
    })

    await page.press()
    await page.answer('confirm')

    expect(page.wrapper.get('[role="alert"]').text()).toBe('This is your last way to sign in.')
    expect(page.reload).toHaveBeenCalledTimes(1)
  })

  it('takes no second press, and says after the page was left what was refused', async () => {
    stubWebAuthn()
    let respond!: (response: Response) => void
    const page = await opened({ remove: () => new Promise<Response>((done) => (respond = done)) })
    await page.press()
    await page.answer('confirm')

    expect(page.button().attributes('aria-disabled')).toBe('true')
    await page.press()
    expect(page.wrapper.find('dialog .modal-box').exists()).toBe(false)

    page.wrapper.unmount()
    respond(problem(500, 'internal_error'))
    await flushPromises()

    expect(page.toasted()).toEqual([
      'Removing the password failed. Something went wrong on the server. Try again.',
    ])
  })
})
