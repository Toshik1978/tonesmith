import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, stubApi } from '../../testing/apiStub'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { classesOf, each, expectNewLook } from '../../testing/newLook'

type SecurityEvent = components['schemas']['SecurityEvent']

const path = '/api/v1/admin/security-events'

function event(overrides: Partial<SecurityEvent> & { id: string }): SecurityEvent {
  return {
    occurred_at: '2026-03-04T05:06:07Z',
    kind: 'sign_in_succeeded',
    actor: 'admin@example.com',
    target: 'admin@example.com',
    ip: '192.0.2.1',
    ...overrides,
  }
}

// detail types a detail the way the server sends it; the schema leaves it an object of unknown content.
function detail(extras: Record<string, unknown>): SecurityEvent['detail'] {
  return extras as unknown as SecurityEvent['detail']
}

const newest = event({
  id: '00000000-0000-4000-8000-000000000003',
  occurred_at: '2026-03-04T05:06:07Z',
  kind: 'user_disabled',
  actor: 'admin@example.com',
  target: 'olive@example.com',
})
const middle = event({
  id: '00000000-0000-4000-8000-000000000002',
  occurred_at: '2026-03-03T05:06:07Z',
  kind: 'sign_in_failed',
  actor: null,
  target: 'nobody@example.com',
})
const oldest = event({
  id: '00000000-0000-4000-8000-000000000001',
  occurred_at: '2026-03-02T05:06:07Z',
  kind: 'invite_issued',
  actor: 'admin@example.com',
  target: 'new@example.com',
})

interface Options {
  attachTo?: HTMLElement
  respond?: (request: Request) => Response | Promise<Response>
  isAdmin?: boolean
  me?: () => Response
}

// opened mounts the application's router view on the Security events page, signed in as an administrator.
async function opened(options: Options = {}) {
  const { client, fetch } = stubApi({
    'GET /api/v1/me': options.me ?? (() => meResponse({ is_admin: options.isAdmin ?? true })),
    [`GET ${path}`]: options.respond ?? (() => Response.json({ events: [newest, middle, oldest] })),
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/admin/security-events')
  const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
    attachTo: options.attachTo,
    global: {
      plugins: [router],
      provide: {
        [sessionKey as symbol]: session,
        [apiKey as symbol]: client,
        [toastsKey as symbol]: createToasts(),
      },
    },
  })
  await flushPromises()

  return { wrapper, router, fetch }
}

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

function rows(wrapper: Wrapper) {
  return wrapper.findAll('tbody tr').map((row) => row.findAll('td').map((cell) => cell.text()))
}

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

afterEach(() => {
  document.body.innerHTML = ''
})

enableAutoUnmount(afterEach)

describe('Security events page', () => {
  it('lists the events in the order the server gives them, newest first, in readable words', async () => {
    const { wrapper } = await opened()

    expect(rows(wrapper)).toEqual([
      [
        dateTime.format(new Date(newest.occurred_at)),
        'User disabled',
        'admin@example.com',
        'olive@example.com',
        '',
        '192.0.2.1',
      ],
      [
        dateTime.format(new Date(middle.occurred_at)),
        'Sign-in failed',
        'None',
        'nobody@example.com',
        '',
        '192.0.2.1',
      ],
      [
        dateTime.format(new Date(oldest.occurred_at)),
        'Invite issued',
        'admin@example.com',
        'new@example.com',
        '',
        '192.0.2.1',
      ],
    ])
  })

  it('makes the table box a region of its own name that the keyboard can reach', async () => {
    const { wrapper } = await opened()

    const box = wrapper.get('section[aria-label="Security events table"]')
    expect(box.attributes('tabindex')).toBe('0')
    expect(box.find('table').exists()).toBe(true)
  })

  it('names the table by the heading of the page and gives its columns headers', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('#security-events-heading').text()).toBe('Security events')
    expect(wrapper.findAll('thead th').map((cell) => cell.text())).toEqual([
      'Time',
      'Event',
      'Actor',
      'Target',
      'Detail',
      'Address',
    ])
  })

  it('gives the time of an event as a machine-readable time as well', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('tbody time').attributes('datetime')).toBe(newest.occurred_at)
  })

  it('shows the address an event came from, and none for one without', async () => {
    const { wrapper } = await opened({
      respond: () =>
        Response.json({
          events: [
            event({ id: 'a', ip: '2001:db8::7' }),
            event({ id: 'b', actor: null, ip: null }),
          ],
        }),
    })

    expect(rows(wrapper).map((row) => row[5])).toEqual(['2001:db8::7', 'None'])
  })

  it('names the revocation of a reset link and who revoked it for whom', async () => {
    const revoked = event({
      id: 'r',
      kind: 'reset_link_revoked',
      actor: 'admin@example.com',
      target: 'olive@example.com',
      ip: '198.51.100.4',
    })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [revoked] }) })

    expect(rows(wrapper)[0].slice(1)).toEqual([
      'Reset link revoked',
      'admin@example.com',
      'olive@example.com',
      '',
      '198.51.100.4',
    ])
  })

  it('names the events of the authenticator, the recovery codes, the passkeys and the password', async () => {
    const kinds = [
      'authenticator_added',
      'authenticator_removed',
      'recovery_codes_created',
      'recovery_code_used',
      'passkey_added',
      'passkey_removed',
      'password_removed',
    ]
    const { wrapper } = await opened({
      respond: () => Response.json({ events: kinds.map((kind) => event({ id: kind, kind })) }),
    })

    expect(rows(wrapper).map((row) => row[1])).toEqual([
      'Authenticator app added',
      'Authenticator app removed',
      'Recovery codes created',
      'Recovery code used',
      'Passkey added',
      'Passkey removed',
      'Password removed',
    ])
  })

  it('has words of its own for every kind of event that the service records', async () => {
    const source = readFileSync(resolve('../internal/securitylog/securitylog.go'), 'utf8')
    const kinds = [...source.matchAll(/Kind\s+= "([a-z_]+)"/g)].map((match) => match[1])
    const page = readFileSync(resolve('src/pages/admin/SecurityEvents.vue'), 'utf8')

    expect(kinds.length).toBeGreaterThan(20)
    expect(kinds.filter((kind) => !new RegExp(`^  ${kind}:`, 'm').test(page))).toEqual([])
  })

  it('shows an event with an unknown kind in words of its own', async () => {
    const { wrapper } = await opened({
      respond: () =>
        Response.json({ events: [event({ id: 'x', kind: 'something_new_happened' })] }),
    })

    expect(rows(wrapper)[0][1]).toBe('Something new happened')
  })

  it('names a deleted actor or target by the ID, which is all that is left', async () => {
    const deleted = event({
      id: 'd',
      kind: 'user_deleted',
      target: null,
      target_id: '3c1d9a52-7f0e-4b6a-9c58-2d4e6f8a0b1c',
    })
    const wasActor = event({
      id: 'a',
      kind: 'user_disabled',
      actor: null,
      actor_id: '3c1d9a52-7f0e-4b6a-9c58-2d4e6f8a0b1c',
      target: 'olive@example.com',
    })
    const forgotten = event({ id: 'f', kind: 'invite_issued', target: null })
    const { wrapper } = await opened({
      respond: () => Response.json({ events: [deleted, wasActor, forgotten] }),
    })

    expect(rows(wrapper)[0][3]).toBe('Deleted user (ID 3c1d9a52-7f0e-4b6a-9c58-2d4e6f8a0b1c)')
    expect(rows(wrapper)[1][2]).toBe('Deleted user (ID 3c1d9a52-7f0e-4b6a-9c58-2d4e6f8a0b1c)')
    expect(rows(wrapper)[2][3]).toBe('Deleted user')
  })

  it('shows none where an event never has an actor or a target', async () => {
    const refused = event({ id: 's', kind: 'sign_in_failed', actor: null, target: null })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [refused] }) })

    expect(rows(wrapper)[0].slice(2, 4)).toEqual(['None', 'None'])
  })

  it('names the operator command as the actor of an event without a user and an address', async () => {
    const operator = event({
      id: 'o',
      kind: 'instance_setting_changed',
      actor: null,
      target: null,
      ip: null,
      detail: detail({ key: 'auth.password_sign_in' }),
    })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [operator] }) })

    expect(rows(wrapper)[0].slice(1)).toEqual([
      'Instance setting changed',
      'Operator command',
      'None',
      'Setting: auth.password_sign_in',
      'None',
    ])
  })

  it('names nobody as the target of what was done to a shared library', async () => {
    const kinds = ['library_connected', 'library_shared', 'library_disconnected']
    const { wrapper } = await opened({
      respond: () =>
        Response.json({ events: kinds.map((kind) => event({ id: kind, kind, target: null })) }),
    })

    expect(rows(wrapper).map((row) => row[3])).toEqual(['None', 'None', 'None'])
  })

  it('shows the key of an instance setting that an administrator changed', async () => {
    const changed = event({
      id: 'k',
      kind: 'instance_setting_changed',
      target: null,
      detail: detail({ key: 'auth.password_sign_in' }),
    })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [changed] }) })

    expect(rows(wrapper)[0].slice(2)).toEqual([
      'admin@example.com',
      'None',
      'Setting: auth.password_sign_in',
      '192.0.2.1',
    ])
  })

  it('shows the provider and the action of a provider change, and nothing else of its detail', async () => {
    const created = event({
      id: 'p1',
      kind: 'provider_changed',
      target: null,
      detail: detail({ provider: 'example-idp', action: 'created' }),
    })
    const renamed = event({
      id: 'p2',
      kind: 'provider_changed',
      target: null,
      detail: detail({
        provider: 'new-idp',
        action: 'updated',
        previous_slug: 'old-idp',
        secret: 'hunter2',
      }),
    })
    const { wrapper } = await opened({
      respond: () => Response.json({ events: [created, renamed] }),
    })

    expect(rows(wrapper).map((row) => row[4])).toEqual([
      'Provider: example-idp, created',
      'Provider: new-idp, updated',
    ])
    expect(wrapper.text()).not.toContain('hunter2')
  })

  it('shows no detail for kinds that have none to show, even when the server sends some', async () => {
    const other = event({
      id: 'z',
      kind: 'sign_in_failed',
      actor: null,
      target: 'nobody@example.com',
      detail: detail({ method: 'password', reason: 'wrong_password' }),
    })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [other] }) })

    expect(rows(wrapper)[0][4]).toBe('')
  })

  it('shows none as the target of a failed sign-in that names no account', async () => {
    const refused = event({
      id: 'r',
      kind: 'sign_in_failed',
      actor: null,
      target: null,
      detail: detail({ provider: 'example-idp', reason: 'unlinked' }),
    })
    const { wrapper } = await opened({ respond: () => Response.json({ events: [refused] }) })

    expect(rows(wrapper)[0].slice(2, 4)).toEqual(['None', 'None'])
  })

  it('shows an empty state when there are no events', async () => {
    const { wrapper } = await opened({ respond: () => Response.json({ events: [] }) })

    expect(wrapper.find('table').exists()).toBe(false)
    expect(wrapper.text()).toContain('No security events yet')
    expect(wrapper.find('button[data-action="load-more"]').exists()).toBe(false)
  })

  it('offers no way to load more when the server gives no cursor', async () => {
    const { wrapper } = await opened()

    expect(wrapper.find('button[data-action="load-more"]').exists()).toBe(false)
  })

  it('loads the next page with the cursor and adds it below, until there is none', async () => {
    const requests: string[] = []
    const { wrapper } = await opened({
      respond: (request) => {
        const cursor = new URL(request.url).searchParams.get('cursor')
        requests.push(cursor ?? '')

        return Response.json(
          cursor
            ? { events: [oldest], next_cursor: null }
            : { events: [newest, middle], next_cursor: 'cursor-1' },
        )
      },
    })
    expect(rows(wrapper)).toHaveLength(2)

    await wrapper.get('button[data-action="load-more"]').trigger('click')
    await flushPromises()

    expect(requests).toEqual(['', 'cursor-1'])
    expect(rows(wrapper).map((row) => row[1])).toEqual([
      'User disabled',
      'Sign-in failed',
      'Invite issued',
    ])
    expect(wrapper.find('button[data-action="load-more"]').exists()).toBe(false)
  })

  it('keeps what is shown and says so when a further page cannot be loaded, and lets the admin retry', async () => {
    let failing = true
    const { wrapper } = await opened({
      respond: (request) => {
        if (new URL(request.url).searchParams.get('cursor')) {
          return failing
            ? problem(500, 'internal_error')
            : Response.json({ events: [oldest], next_cursor: null })
        }

        return Response.json({ events: [newest, middle], next_cursor: 'cursor-1' })
      },
    })

    await wrapper.get('button[data-action="load-more"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('could not be loaded')
    expect(rows(wrapper)).toHaveLength(2)

    failing = false
    await wrapper.get('button[data-action="load-more"]').trigger('click')
    await flushPromises()

    expect(rows(wrapper)).toHaveLength(3)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('does not ask for the same page twice while one is being loaded', async () => {
    let release: (response: Response) => void = () => {}
    let calls = 0
    const { wrapper } = await opened({
      respond: (request) => {
        calls++
        if (!new URL(request.url).searchParams.get('cursor')) {
          return Response.json({ events: [newest], next_cursor: 'cursor-1' })
        }

        return new Promise<Response>((resolve) => (release = resolve))
      },
    })

    const button = wrapper.get('button[data-action="load-more"]')
    await button.trigger('click')
    await button.trigger('click')
    release(Response.json({ events: [oldest], next_cursor: null }))
    await flushPromises()

    expect(calls).toBe(2)
    expect(rows(wrapper)).toHaveLength(2)
  })

  it('says so when the server no longer counts the user as an administrator', async () => {
    const { wrapper } = await opened({
      respond: () => problem(403, 'forbidden', 'Only administrators can do this.'),
    })

    expect(wrapper.get('[role="alert"]').text()).toContain('Only administrators')
    expect(wrapper.find('[data-action="retry"]').exists()).toBe(false)
    expect(wrapper.find('table').exists()).toBe(false)
  })

  it('says that the events are loading until the first answer', async () => {
    let release: (response: Response) => void = () => {}
    const { wrapper } = await opened({
      respond: () => new Promise<Response>((resolve) => (release = resolve)),
    })

    await vi.waitFor(() =>
      expect(wrapper.get('[role="status"]').text()).toBe('Loading security events…'),
    )
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)

    release(Response.json({ events: [newest] }))
    await flushPromises()

    expect(wrapper.find('[role="status"]').exists()).toBe(false)
  })

  it('says so when the events cannot be loaded, and loads the first page again on request', async () => {
    let failing = true
    const { wrapper } = await opened({
      attachTo: document.body,
      respond: () =>
        failing ? problem(500, 'internal_error') : Response.json({ events: [newest, middle] }),
    })

    expect(wrapper.get('[role="alert"]').text()).toContain('could not be loaded')
    expect(wrapper.get('[role="alert"]').text()).not.toContain('Try again')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('No security events yet')

    failing = false
    ;(wrapper.get('[data-action="retry"]').element as HTMLElement).focus()
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(rows(wrapper)).toHaveLength(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('#security-events-heading').element)
  })

  it('keeps the retry button and its focus while the first page fails again', async () => {
    const { wrapper } = await opened({
      attachTo: document.body,
      respond: () => problem(500, 'internal_error'),
    })
    const button = wrapper.get('[data-action="retry"]').element as HTMLElement
    button.focus()

    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-action="retry"]').element).toBe(button)
    expect(document.activeElement).toBe(button)
  })

  it('offers no retry when a further page fails: Load more is the retry', async () => {
    const { wrapper } = await opened({
      respond: (request) =>
        new URL(request.url).searchParams.get('cursor')
          ? problem(500, 'internal_error')
          : Response.json({ events: [newest], next_cursor: 'cursor-1' }),
    })

    await wrapper.get('button[data-action="load-more"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('Try again')
    expect(wrapper.find('[data-action="retry"]').exists()).toBe(false)
    expect(wrapper.find('button[data-action="load-more"]').exists()).toBe(true)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    let calls = 0
    const { router } = await opened({
      me: () => (calls++ === 0 ? meResponse() : problem(401, 'unauthenticated')),
      respond: () => problem(401, 'unauthenticated'),
    })

    expect(router.currentRoute.value.fullPath).toBe(
      '/sign-in?redirect=/settings/admin/security-events',
    )
  })

  it('is refused by the router for a user who is not an administrator', async () => {
    const { router, fetch } = await opened({ isAdmin: false })

    expect(router.currentRoute.value.name).toBe('library')
    expect(fetch.mock.calls.map(([r]) => new URL(r.url).pathname)).not.toContain(path)
  })

  it('says that it failed when a login in front of the service, which has no sign-in page here, has ended', async () => {
    const { wrapper } = await opened({
      me: () => meResponse({ external_auth: true }),
      respond: () => new Response('', { status: 401 }),
    })

    expect(wrapper.get('[role="alert"]').text()).toContain('could not be loaded')
  })
})

describe('Security events page, its look', () => {
  it('takes it from the recipes, and draws the table with utilities', async () => {
    const { wrapper } = await opened({
      respond: (request) =>
        new URL(request.url).searchParams.get('cursor')
          ? problem(500, 'internal_error')
          : Response.json({ events: [newest, middle], next_cursor: 'cursor-1' }),
    })
    await wrapper.get('button[data-action="load-more"]').trigger('click')
    await flushPromises()

    expect(classesOf(wrapper.get('h3'))).toBe('title-section')
    expect(classesOf(wrapper.get('[role="alert"]'))).toBe(alertVariants({ variant: 'destructive' }))
    expect(classesOf(wrapper.get('button[data-action="load-more"]'))).toBe(
      buttonVariants({ variant: 'outline' }),
    )
    expect(classesOf(wrapper.get('section[tabindex="0"]'))).toContain('focus-visible:outline-ring')
    expect(classesOf(wrapper.get('table'))).toBe('w-full text-left text-sm')
    for (const classes of each(wrapper, 'tr')) {
      expect(classes).toBe('border-b border-border')
    }
    for (const classes of each(wrapper, 'th')) {
      expect(classes).toBe(
        'px-3 py-2 align-middle font-semibold whitespace-nowrap text-muted-foreground',
      )
    }
    for (const classes of each(wrapper, 'td')) {
      expect(classes).toBe('px-3 py-2 align-middle')
    }
    expectNewLook(wrapper)
  })
})
