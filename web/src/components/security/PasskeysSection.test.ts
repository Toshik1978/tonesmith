import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, problemWithFields, stubApi, type Me } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { refusing, removeWebAuthn, stubWebAuthn, waiting } from '../../testing/webauthn'
import PasskeysSection from './PasskeysSection.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'
import { daisyClassesIn } from '../../testing/recipeClasses'

// How a user adds, renames and removes passkeys. A question comes before what cannot be undone (001/FR-056).

type Passkey = components['schemas']['Passkey']
type Responder = (request: Request) => Response | Promise<Response>

const laptop: Passkey = {
  id: '0192f3a0-1c1e-7000-8000-00000000000a',
  name: 'Laptop',
  created_at: '2026-12-01T08:00:00Z',
  last_used_at: '2026-12-02T08:00:00Z',
}
const phone: Passkey = {
  id: '0192f3a0-1c1e-7000-8000-00000000000b',
  name: 'Phone',
  created_at: '2026-12-03T08:00:00Z',
  last_used_at: null,
}
const ceremony = { ceremony_id: '0192f3a0-1c1e-7000-8000-000000000001', options: {} }

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

enableAutoUnmount(afterEach)
afterEach(removeWebAuthn)

async function opened({
  passkeys = [],
  available = true,
  me = {},
  routes = {},
}: {
  passkeys?: Passkey[]
  available?: boolean
  me?: Partial<Me>
  routes?: Record<string, Responder>
} = {}) {
  const sent: { request: string; body: string }[] = []
  const answers: Record<string, Responder> = {
    'POST /api/v1/me/passkeys/start': () => Response.json(ceremony),
    'POST /api/v1/me/passkeys': () => Response.json(phone, { status: 201 }),
    [`PATCH /api/v1/me/passkeys/${laptop.id}`]: () => Response.json(laptop),
    [`DELETE /api/v1/me/passkeys/${laptop.id}`]: () => new Response(null, { status: 204 }),
    ...routes,
  }
  const recorded = Object.entries(answers).map(([request, respond]): [string, Responder] => [
    request,
    async (asked) => {
      sent.push({ request, body: await asked.clone().text() })

      return respond(asked)
    },
  ])
  let signedIn = true
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      signedIn ? meResponse({ is_admin: false, ...me }) : problem(401, 'unauthenticated'),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/me/identities': () => Response.json([]),
    ...Object.fromEntries(recorded),
  })
  const otherUser = vi.fn()
  const session = createSession(client, otherUser)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/security')
  const toasts = createToasts()
  const reload = vi.fn(async () => {})
  const wrapper = mount(PasskeysSection, {
    attachTo: document.body,
    props: { passkeys, available, reload },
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
  const press = async (name: string, at = 0) => {
    const found = wrapper
      .findAll('button')
      .filter((b) => b.text() === name && !b.element.closest('dialog'))[at]!
    ;(found.element as HTMLElement).focus()
    await found.trigger('click')
    await flushPromises()
  }
  const add = async (name: string) => {
    await wrapper.get('input[name="passkey_name"]').setValue(name)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }
  const dialog = () => wrapper.get('dialog[role="alertdialog"]')
  const answer = async (action: 'confirm' | 'cancel') => {
    await dialog().get(`[data-action="${action}"]`).trigger('click')
    await flushPromises()
  }
  const alert = () => wrapper.find('[role="alert"]')
  const toasted = () => toasts.items.value.map((toast) => toast.message)
  const requests = () => sent.map(({ request }) => request)
  const end = () => {
    signedIn = false
  }

  return {
    wrapper,
    router,
    session,
    reload,
    sent,
    requests,
    button,
    press,
    add,
    dialog,
    answer,
    alert,
    toasted,
    end,
    otherUser,
  }
}

const focused = () => document.activeElement as HTMLElement

describe('the passkeys of an account', () => {
  it('are listed with their names and dates', async () => {
    stubWebAuthn()
    const { wrapper } = await opened({ passkeys: [laptop, phone] })

    expect(wrapper.get('h4').text()).toBe('Passkeys')
    const rows = wrapper.findAll('li')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('Laptop')
    expect(rows[0]!.findAll('time').map((time) => time.attributes('datetime'))).toEqual([
      laptop.created_at,
      laptop.last_used_at,
    ])
    expect(rows[1]!.text()).toContain('Never used')
    // A button of a row says to a screen reader whose it is.
    for (const row of rows) {
      const name = row.get('[data-name]').attributes('id')
      expect(row.findAll('button').map((b) => b.attributes('aria-describedby'))).toEqual([
        name,
        name,
      ])
    }
  })

  it('adds one that the device made, under the name given', async () => {
    const device = stubWebAuthn()
    const page = await opened()
    expect(page.wrapper.text()).toContain('You have no passkey yet.')
    expect(page.wrapper.text()).toContain('needs a recent sign-in')

    await page.add('  Phone ')

    expect(device.create).toHaveBeenCalledTimes(1)
    expect(JSON.parse(page.sent.at(-1)!.body)).toEqual({
      ceremony_id: ceremony.ceremony_id,
      credential: { id: 'made-up-credential', type: 'public-key' },
      name: 'Phone',
    })
    expect(page.reload).toHaveBeenCalledTimes(1)
    expect(page.toasted()).toEqual(['The passkey Phone is added.'])
    expect((page.wrapper.get('input[name="passkey_name"]').element as HTMLInputElement).value).toBe(
      '',
    )
  })

  it.each([
    ['', 'Give the passkey a name.'],
    ['   ', 'Give the passkey a name.'],
    ['n'.repeat(81), 'Use a name of at most 80 characters.'],
  ])('asks nothing of the device for the name %j', async (name, message) => {
    const device = stubWebAuthn()
    const { wrapper, add, requests } = await opened()

    await add(name)

    const field = wrapper.get('input[name="passkey_name"]')
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).text()).toBe(message)
    expect(focused()).toBe(field.element)
    expect(requests()).toEqual([])
    expect(device.create).not.toHaveBeenCalled()
  })

  it('shows at the field why the server refused the name', async () => {
    stubWebAuthn()
    const { wrapper, add, alert } = await opened({
      routes: {
        'POST /api/v1/me/passkeys': () =>
          problemWithFields([
            { field: 'name', message: 'Enter a name without control characters.' },
          ]),
      },
    })

    await add('Phone')

    expect(wrapper.get('input[name="passkey_name"]').attributes('aria-invalid')).toBe('true')
    expect(wrapper.text()).toContain('Enter a name without control characters.')
    expect(alert().exists()).toBe(false)
  })

  it('says nothing when the person closes the dialog of the device', async () => {
    stubWebAuthn({ create: refusing('NotAllowedError') })
    const { add, alert, requests, toasted, button } = await opened()

    await add('Phone')

    expect(alert().exists()).toBe(false)
    expect(toasted()).toEqual([])
    expect(requests()).toEqual(['POST /api/v1/me/passkeys/start'])
    expect(button('Add a passkey')!.attributes('aria-disabled')).toBeUndefined()
  })

  it.each([
    ['InvalidStateError', 'This device has a passkey of your account already.'],
    ['SecurityError', 'The passkey could not be made. Try again.'],
  ])('says what %s of the device means', async (name, message) => {
    stubWebAuthn({ create: refusing(name) })
    const { add, alert } = await opened()

    await add('Phone')

    expect(alert().text()).toBe(message)
  })

  it.each([
    [422, 'passkey_refused', 'The passkey was not accepted.'],
    [409, 'passkey_exists', 'This passkey is in use already.'],
  ])('shows a refused answer (%i %s)', async (status, code, detail) => {
    stubWebAuthn()
    const { add, alert, reload } = await opened({
      routes: { 'POST /api/v1/me/passkeys': () => problem(status, code, detail) },
    })

    await add('Phone')

    expect(alert().text()).toBe(detail)
    expect(reload).not.toHaveBeenCalled()
  })

  it('offers to sign in again when the sign-in is too old', async () => {
    stubWebAuthn()
    const { add, wrapper } = await opened({
      routes: {
        'POST /api/v1/me/passkeys/start': () => problem(403, 'reconfirmation_required'),
      },
    })

    await add('Phone')

    expect(wrapper.text()).toContain('Adding a passkey needs a recent sign-in.')
    expect(wrapper.find('[data-action="sign-in-again"]').exists()).toBe(true)
  })

  it('takes no second press while the dialog of the device is open', async () => {
    const device = stubWebAuthn({ create: waiting })
    const { wrapper, add, requests, button } = await opened({ passkeys: [laptop] })

    await add('Phone')
    await add('Phone')

    expect(device.create).toHaveBeenCalledTimes(1)
    expect(requests()).toHaveLength(1)
    for (const name of ['Add a passkey', 'Rename', 'Remove']) {
      expect(button(name)!.attributes('aria-disabled')).toBe('true')
    }
    expect(wrapper.get('[role="status"]').text()).toBe('Waiting for your device…')
  })

  it('closes the dialog of the device when the page is left', async () => {
    const device = stubWebAuthn({ create: waiting })
    const { wrapper, add, requests, toasted } = await opened()
    await add('Phone')

    wrapper.unmount()
    await flushPromises()

    expect(device.create.mock.calls[0]![0].signal!.aborted).toBe(true)
    expect(requests()).toEqual(['POST /api/v1/me/passkeys/start'])
    expect(toasted()).toEqual([])
  })

  it('says in a toast what was refused after the page was left', async () => {
    stubWebAuthn()
    let respond!: (response: Response) => void
    const { wrapper, add, toasted } = await opened({
      routes: {
        'POST /api/v1/me/passkeys': () => new Promise<Response>((done) => (respond = done)),
      },
    })
    await add('Phone')

    wrapper.unmount()
    respond(problem(422, 'passkey_refused', 'The passkey was not accepted.'))
    await flushPromises()

    expect(toasted()).toEqual(['Adding the passkey failed. The passkey was not accepted.'])
  })

  // The device has made it for the account the page was loaded for, so it must not be kept for another one.
  it('adds nothing for an account that another tab signed in to meanwhile', async () => {
    stubWebAuthn()
    const { add, otherUser, sent } = await opened({
      routes: {
        'POST /api/v1/me/passkeys': (request) =>
          request.headers.get('ToneSmith-Expected-User')
            ? problem(409, 'other_user_signed_in')
            : Response.json(phone, { status: 201 }),
      },
    })

    await add('Phone')

    expect(sent).toHaveLength(2)
    expect(otherUser).toHaveBeenCalledOnce()
  })

  it('leads to sign in when the session has ended', async () => {
    stubWebAuthn()
    const { add, router, end } = await opened({
      routes: { 'POST /api/v1/me/passkeys/start': () => problem(401, 'unauthenticated') },
    })
    end()

    await add('Phone')

    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it.each([
    ['this instance', false, true, 'This instance cannot use passkeys: it needs a domain name.'],
    ['this browser', true, false, 'This browser cannot use passkeys.'],
  ])('offers no passkey to add where %s cannot use them', async (_, available, supported, says) => {
    if (supported) {
      stubWebAuthn()
    }
    const { wrapper, button } = await opened({ available, passkeys: [laptop] })

    expect(wrapper.text()).toContain(says)
    expect(button('Add a passkey')).toBeUndefined()
    expect(wrapper.find('form').exists()).toBe(false)
    // What there is can still be seen and removed.
    expect(button('Remove')).toBeDefined()
  })

  it('renames one, with the focus on the name and then back on the button', async () => {
    stubWebAuthn()
    const { wrapper, press, sent, reload } = await opened({ passkeys: [laptop] })

    await press('Rename')
    const field = wrapper.get('li input')
    expect(focused()).toBe(field.element)
    expect((field.element as HTMLInputElement).value).toBe('Laptop')
    await field.setValue(' Work laptop ')
    await wrapper.get('li form').trigger('submit')
    await flushPromises()

    expect(sent.at(-1)).toEqual({
      request: `PATCH /api/v1/me/passkeys/${laptop.id}`,
      body: '{"name":"Work laptop"}',
    })
    expect(reload).toHaveBeenCalledTimes(1)
    expect(wrapper.find('li form').exists()).toBe(false)
    expect(focused().textContent!.trim()).toBe('Rename')
  })

  it('keeps the form and marks the field for a new name that is refused', async () => {
    stubWebAuthn()
    const { wrapper, press, requests } = await opened({
      passkeys: [laptop],
      routes: {
        [`PATCH /api/v1/me/passkeys/${laptop.id}`]: () =>
          problemWithFields([{ field: 'name', message: 'Not this name.' }]),
      },
    })
    await press('Rename')
    await wrapper.get('li input').setValue('')
    await wrapper.get('li form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Give the passkey a name.')
    expect(requests()).toEqual([])

    await wrapper.get('li input').setValue('Other')
    await wrapper.get('li form').trigger('submit')
    await flushPromises()

    expect(wrapper.get('li input').attributes('aria-invalid')).toBe('true')
    expect(wrapper.text()).toContain('Not this name.')

    await press('Cancel')
    expect(wrapper.find('li form').exists()).toBe(false)
    expect(focused().textContent!.trim()).toBe('Rename')
  })

  it('asks before it removes one, and Cancel removes nothing', async () => {
    stubWebAuthn()
    const { press, dialog, answer, requests, reload, toasted } = await opened({
      passkeys: [laptop],
    })

    await press('Remove')
    expect(dialog().get('h2').text()).toBe('Remove the passkey Laptop?')
    await answer('cancel')
    expect(requests()).toEqual([])

    await press('Remove')
    await answer('confirm')

    expect(requests()).toEqual([`DELETE /api/v1/me/passkeys/${laptop.id}`])
    expect(reload).toHaveBeenCalledTimes(1)
    expect(toasted()).toEqual(['The passkey Laptop is removed.'])
  })

  it('gives the focus to the heading when the row of the removed passkey is gone', async () => {
    stubWebAuthn()
    const page = await opened({ passkeys: [laptop] })
    page.reload.mockImplementation(async () => {
      await page.wrapper.setProps({ passkeys: [] })
    })

    await page.press('Remove')
    await page.answer('confirm')

    expect(page.wrapper.findAll('li')).toHaveLength(0)
    expect(focused()).toBe(page.wrapper.get('h4').element)
  })

  it.each([
    [409, 'last_sign_in_method', 'This is your last way to sign in. Add another one first.', 0],
    [404, 'not_found', 'No such passkey.', 1],
  ])('shows why a removal was refused (%i %s)', async (status, code, detail, loads) => {
    stubWebAuthn()
    const { press, answer, alert, reload } = await opened({
      passkeys: [laptop],
      routes: {
        [`DELETE /api/v1/me/passkeys/${laptop.id}`]: () => problem(status, code, detail),
      },
    })

    await press('Remove')
    await answer('confirm')

    expect(alert().text()).toBe(detail)
    expect(reload).toHaveBeenCalledTimes(loads)
  })

  it('offers to sign in again for a removal too', async () => {
    stubWebAuthn()
    const { press, answer, wrapper } = await opened({
      passkeys: [laptop],
      routes: {
        [`DELETE /api/v1/me/passkeys/${laptop.id}`]: () => problem(403, 'reconfirmation_required'),
      },
    })

    await press('Remove')
    await answer('confirm')

    expect(wrapper.text()).toContain('Removing a passkey needs a recent sign-in.')
  })
})

describe('the look of the passkeys', () => {
  const drawn = (variant: 'default' | 'outline' | 'ghost') => buttonVariants({ variant }).split(' ')
  const box = ['flex', 'flex-col', 'gap-2', 'rounded-lg', 'border', 'border-border', 'p-4']

  it('draws each passkey, its facts and the form that adds one', async () => {
    stubWebAuthn()
    const { wrapper, button } = await opened({ passkeys: [laptop, phone] })

    expect(wrapper.get('h4').classes()).toEqual(['title-sub'])
    const rows = wrapper.findAll('li')
    expect(rows).toHaveLength(2)
    for (const row of rows) {
      expect(row.classes()).toEqual(box)
      expect(row.get('[data-name]').classes()).toEqual(['font-semibold', 'break-words'])
      expect(row.get('time').element.parentElement!.classList.value).toBe(
        'text-sm text-muted-foreground',
      )
    }
    expect(button('Rename')!.classes()).toEqual(drawn('outline'))
    expect(button('Remove')!.classes()).toEqual(drawn('outline'))
    expect(button('Add a passkey')!.classes()).toEqual(drawn('default'))
    expect(wrapper.get('label').classes()).toEqual(['font-semibold'])
    expect(wrapper.get('input').classes()).toEqual(inputClass.split(' '))
    expect(wrapper.get('[role="status"]').classes()).toEqual(['text-sm', 'text-muted-foreground'])
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the form that renames one, and its refused name', async () => {
    stubWebAuthn()
    const { wrapper, press, button } = await opened({
      passkeys: [laptop],
      routes: {
        [`PATCH /api/v1/me/passkeys/${laptop.id}`]: () =>
          problemWithFields([{ field: 'name', message: 'Too long.' }]),
      },
    })

    await press('Rename')
    await wrapper.get('li form').trigger('submit')
    await flushPromises()

    const field = wrapper.get('li input')
    expect(field.classes()).toEqual(inputClass.split(' '))
    expect(wrapper.get('li label').classes()).toEqual(['font-semibold'])
    expect(wrapper.get(`[id="${field.attributes('aria-describedby')}"]`).classes()).toEqual([
      'text-destructive',
    ])
    expect(button('Save name')!.classes()).toEqual(drawn('default'))
    expect(button('Cancel')!.classes()).toEqual(drawn('ghost'))
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws a refusal that is about no field, and a refused new passkey', async () => {
    stubWebAuthn()
    let field = false
    const { wrapper, add, alert } = await opened({
      routes: {
        'POST /api/v1/me/passkeys': () =>
          field
            ? problemWithFields([{ field: 'name', message: 'Too long.' }])
            : problem(409, 'passkey_exists', 'This passkey is in use already.'),
      },
    })

    await add('Phone')

    expect(alert().classes()).toEqual(alertVariants({ variant: 'destructive' }).split(' '))
    field = true
    await add('Phone')
    const id = wrapper.get('input[name="passkey_name"]').attributes('aria-describedby')
    expect(wrapper.get(`[id="${id}"]`).classes()).toEqual(['text-destructive'])
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})
