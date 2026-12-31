import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import AccountExport from './AccountExport.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

enableAutoUnmount(afterEach)

const archive = () =>
  new Response(new Uint8Array([0x50, 0x4b, 3, 4]), {
    headers: {
      'content-type': 'application/zip',
      'content-disposition': 'attachment; filename=tonesmith-export-20261209.zip',
    },
  })

async function opened(export_: () => Response) {
  let signedIn = true
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => (signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'POST /api/v1/me/export': () => {
      const response = export_()
      signedIn = response.status !== 401

      return response
    },
  })
  const otherUser = vi.fn()
  const session = createSession(client, otherUser)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/account')
  const wrapper = mount(AccountExport, {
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
  const exports = () =>
    fetch.mock.calls.filter(([request]) => request.url.endsWith('/api/v1/me/export')).length

  return { wrapper, exports, router, toasts, fetch, otherUser }
}

describe('data export', () => {
  const createObjectURL = vi.fn<(blob: Blob) => string>(() => 'blob:made-up')
  const revokeObjectURL = vi.fn()
  let downloads: string[]

  beforeEach(() => {
    downloads = []
    URL.createObjectURL = createObjectURL
    URL.revokeObjectURL = revokeObjectURL
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      downloads.push(this.download)
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    createObjectURL.mockClear()
    revokeObjectURL.mockClear()
  })

  it('says what the archive holds and offers it', async () => {
    const { wrapper } = await opened(archive)

    expect(wrapper.get('h4').text()).toBe('Export your data')
    expect(wrapper.text().replace(/\s+/g, ' ')).toContain(
      'your account, your passkeys, your linked identities, your active sessions, your settings, your security events, your songs with their links, your search sites and what is yours in the Library, with your corrections. Files are named in it, not included.',
    )
    expect(wrapper.get('button').text()).toBe('Download my data')
    expect(wrapper.get('[role="status"]').text()).toBe('')
  })

  it('downloads the archive under the name the server gives it', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    const { wrapper, exports } = await opened(archive)

    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(exports()).toBe(1)
    expect(createObjectURL.mock.calls[0]?.[0].size).toBe(4)
    expect(downloads).toEqual(['tonesmith-export-20261209.zip'])
    vi.runAllTimers()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:made-up')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('says what runs and does not start a second download meanwhile', async () => {
    const { wrapper, exports } = await opened(archive)
    const button = wrapper.get('button')

    await button.trigger('click')
    expect(button.attributes('aria-disabled')).toBe('true')
    expect(wrapper.get('[role="status"]').text()).toBe('Preparing your data…')
    await button.trigger('click')
    await flushPromises()

    expect(exports()).toBe(1)
    expect(button.attributes('aria-disabled')).toBeUndefined()
    expect(wrapper.get('[role="status"]').text()).toBe('')
  })

  it.each<[string, () => Response, string]>([
    [
      'the server fails',
      () => problem(500, 'internal'),
      'Something went wrong on the server. Try again.',
    ],
    [
      'the server cannot be reached',
      () => {
        throw new TypeError('network down')
      },
      'The server did not answer. Try again.',
    ],
  ])('says so when %s, and downloads nothing', async (_, answer, message) => {
    const { wrapper } = await opened(answer)

    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toBe(message)
    expect(downloads).toEqual([])
  })

  it('hands over nothing of another user who has signed in since, and has the page loaded anew', async () => {
    const { wrapper, fetch, otherUser } = await opened(() =>
      problem(409, 'other_user_signed_in', 'Another account is signed in.'),
    )

    await wrapper.get('button').trigger('click')
    await flushPromises()

    const sent = fetch.mock.calls.at(-1)![0]
    expect(sent.headers.get('ToneSmith-Expected-User')).toBe(
      ((await meResponse().json()) as { id: string }).id,
    )
    expect(otherUser).toHaveBeenCalledOnce()
    expect(downloads).toEqual([])
  })

  it('says in a toast that it failed when the page was left meanwhile', async () => {
    const { wrapper, toasts } = await opened(() => problem(500, 'internal'))

    await wrapper.get('button').trigger('click')
    wrapper.unmount()
    await flushPromises()

    expect(toasts.items.value.map((toast) => toast.message)).toEqual([
      'Exporting your data failed. Something went wrong on the server. Try again.',
    ])
  })

  it('leads to sign in when the session has ended', async () => {
    const { wrapper, router, toasts } = await opened(() => problem(401, 'unauthenticated'))

    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(downloads).toEqual([])
    expect(router.currentRoute.value.query).toEqual({ redirect: '/settings/account' })
    expect(toasts.items.value.map((toast) => toast.message)).toEqual([
      'Your session has ended. Sign in again.',
    ])
  })
})

describe('what the export is said to hold', () => {
  it('names the passkeys and the linked identities', async () => {
    const { wrapper } = await opened(archive)

    expect(wrapper.text()).toContain('your passkeys, your linked identities')
  })
})

describe('the look of the export', () => {
  it('draws the title, the action in outline and a refusal', async () => {
    const { wrapper } = await opened(() => problem(500, 'internal'))

    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(wrapper.get('h4').classes()).toEqual(['title-sub'])
    expect(wrapper.get('button').classes()).toEqual(
      buttonVariants({ variant: 'outline' }).split(' '),
    )
    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
  })
})
