import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import type { components } from '../api/schema'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import { expectNewLook } from '../testing/newLook'

// The search over everything that the user may see (US1 of specs/003-library/spec.md, FR-018 to FR-021).

type Result = components['schemas']['LibraryResult']
type ResultPage = components['schemas']['LibraryResultPage']

const book: Result = {
  entry_id: '00000000-0000-4000-8000-000000000001',
  kind: 'book',
  title: 'Guitar Care at Home',
  person: 'Jane Example',
  guessed: false,
  shared: false,
  reason: null,
  file: null,
}

const titled = (title: string, more: Partial<Result> = {}): Result => ({ ...book, title, ...more })

const pageOf = (results: Result[], more: Partial<ResultPage> = {}): ResultPage => ({
  results,
  next_cursor: null,
  has_libraries: true,
  ...more,
})

type Answer = (asked: Record<string, string>) => Response | Promise<Response>

// answerWith answers every request with the same page.
const answerWith =
  (...page: Parameters<typeof pageOf>): Answer =>
  () =>
    Response.json(pageOf(...page))

// opened mounts the application's router view at path. asked holds the query of each search, in order.
async function opened(answer: Answer, { path = '/library', isAdmin = false } = {}) {
  const server = { answer, signedIn: true }
  const asked: Record<string, string>[] = []
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      server.signedIn ? meResponse({ is_admin: isAdmin }) : problem(401, 'unauthenticated'),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/library/entries': (request) => {
      const query = Object.fromEntries(new URL(request.url).searchParams)
      asked.push(query)

      return server.answer(query)
    },
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push(path)
  const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
    attachTo: document.body,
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

  const field = wrapper.find<HTMLInputElement>('input[type="search"]')
  const kinds = wrapper.find<HTMLSelectElement>('select')

  return {
    wrapper,
    router,
    server,
    asked,
    field,
    kinds,
    address: () => router.currentRoute.value.fullPath,
    status: () => wrapper.get('[data-found]').text(),
    rows: () => wrapper.findAll('[data-results] > li').map((row) => row.text()),
    // typed types words without waiting for the pause after them.
    typed: (words: string) => field.setValue(words),
  }
}

type Page = Awaited<ReturnType<typeof opened>>

// pause lets the moment go by after which the search starts by itself.
async function pause() {
  vi.advanceTimersByTime(300)
  await flushPromises()
}

const titlesOf = ({ wrapper }: Page) =>
  wrapper.findAll('[data-results] [data-title]').map((title) => title.text())

const button = ({ wrapper }: Page, name: string) =>
  wrapper.findAll('button').find((found) => found.text() === name)

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})

enableAutoUnmount(afterEach)

afterEach(() => {
  vi.useRealTimers()
  document.body.innerHTML = ''
})

describe('Library page', () => {
  it('lists everything without words, with the kind, title and person of each', async () => {
    const page = await opened(
      answerWith([book, titled('Slow Drill', { kind: 'track', person: '' })]),
    )

    expect(page.asked).toEqual([{}])
    expect(page.wrapper.get('h2').text()).toBe('Library')
    expect(page.rows()).toHaveLength(2)
    expect(page.rows()[0]).toMatch(/^Book\s*Guitar Care at Home\s*Jane Example$/)
    expect(page.rows()[1]).toMatch(/^Track\s*Slow Drill$/)
    expect(page.status()).toBe('2 entries')
    // An entry has no page yet.
    expect(page.wrapper.find('[data-results] a').exists()).toBe(false)
    expectNewLook(page.wrapper)
  })

  it.each([
    ['book', 'Book', 'bg-kind-book'],
    ['course', 'Course', 'bg-kind-lesson'],
    ['tab', 'Tab', 'bg-kind-tab'],
    ['track', 'Track', 'bg-kind-track'],
    ['video', 'Video', 'bg-kind-lesson'],
    ['document', 'Document', 'bg-kind-note'],
    ['other', 'File', 'bg-kind-note'],
  ] as const)('names the kind %s %s, on its colour', async (kind, name, fill) => {
    const { wrapper } = await opened(answerWith([titled('A thing', { kind })]))

    const label = wrapper.get('[data-kind]')
    expect(label.text()).toBe(name)
    expect(label.classes()).toContain(fill)
    expect(label.classes()).toContain(`text-${fill.slice(3)}-foreground`)
  })

  it('says why a result matched where that cannot be seen, and what is guessed or shared', async () => {
    const path = 'Books/Jane Example - Guitar Care at Home/humidity chart.pdf'
    const { rows } = await opened(
      answerWith([
        titled('By name', { reason: 'name' }),
        titled('By file', {
          reason: 'file',
          file: { id: '00000000-0000-4000-8000-000000000002', path, kind: 'document' },
        }),
        titled('By description', { reason: 'description', guessed: true, shared: true }),
        titled('no entry', { entry_id: null, kind: 'other', person: '', guessed: true }),
      ]),
      { path: '/library?q=something' },
    )

    expect(rows()[0]).toMatch(/^Book\s*By name\s*Jane Example$/)
    expect(rows()[1]).toContain(`Found in the file ${path}`)
    expect(rows()[2]).toContain('Found in the description.')
    expect(rows()[2]).toContain('Guessed from the name')
    expect(rows()[2]).toContain('Shared with everyone')
    // A file without an entry is shown by its name, which is no guess.
    expect(rows()[3]).toMatch(/^File\s*no entry$/)
  })

  it('searches once the typing stops, and keeps the words in the address without a history', async () => {
    const page = await opened(
      ({ q }) => Response.json(pageOf(q ? [titled(`About ${q}`)] : [book])),
      { path: '/settings/account' },
    )
    await page.router.push('/library')
    await flushPromises()
    const field = page.wrapper.get<HTMLInputElement>('input[type="search"]')
    field.element.focus()

    for (const words of ['s', 'se', 'set', 'setup ']) {
      await field.setValue(words)
      vi.advanceTimersByTime(200)
      await flushPromises()
    }
    expect(page.asked).toEqual([{}])
    await pause()

    expect(page.asked).toEqual([{}, { q: 'setup' }])
    expect(page.address()).toBe('/library?q=setup')
    expect(titlesOf(page)).toEqual(['About setup'])
    expect(page.status()).toBe('1 result for “setup”')
    // What is typed stays as it is, and so does the focus.
    expect(field.element.value).toBe('setup ')
    expect(document.activeElement).toBe(field.element)

    page.router.back()
    await flushPromises()
    expect(page.address()).toBe('/settings/account')
  })

  it('searches at once on Enter, and not again after the pause', async () => {
    const page = await opened(answerWith([book]))

    await page.typed('setup')
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(page.asked).toEqual([{}, { q: 'setup' }])

    await pause()
    expect(page.asked).toHaveLength(2)

    // The same words ask again, as after a failure.
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(page.asked).toHaveLength(3)
  })

  it('narrows to a kind, which Back takes away again', async () => {
    const page = await opened(answerWith([book, book]), { path: '/library?q=care' })
    expect(page.kinds.findAll('option').map((option) => option.text())).toEqual([
      'All kinds',
      'Books',
      'Courses',
      'Tabs',
      'Tracks',
      'Videos',
      'Documents',
    ])

    await page.kinds.setValue('book')
    await flushPromises()
    expect(page.address()).toBe('/library?q=care&kind=book')
    expect(page.asked.at(-1)).toEqual({ q: 'care', kind: 'book' })
    expect(page.status()).toBe('2 books for “care”')

    page.router.back()
    await flushPromises()
    expect(page.address()).toBe('/library?q=care')
    expect(page.kinds.element.value).toBe('')
    expect(page.asked.at(-1)).toEqual({ q: 'care' })
  })

  it('opens with the words and the kind of the address, and follows it', async () => {
    const page = await opened(answerWith([book]), { path: '/library?q=care&kind=book' })
    expect(page.asked).toEqual([{ q: 'care', kind: 'book' }])
    expect(page.field.element.value).toBe('care')
    expect(page.kinds.element.value).toBe('book')

    // The navigation leads to the Library without either. Words that were just typed do not come back over it.
    await page.typed('careful')
    await page.router.push('/library')
    await pause()

    expect(page.asked).toHaveLength(2)
    expect(page.asked[1]).toEqual({})
    expect(page.field.element.value).toBe('')
  })

  it('takes a kind that there is not for all of them', async () => {
    const page = await opened(answerWith([book]), { path: '/library?kind=songs' })

    expect(page.asked).toEqual([{}])
    expect(page.kinds.element.value).toBe('')
  })

  it('drops an answer that a newer question has overtaken', async () => {
    const waiting: Record<string, (response: Response) => void> = {}
    const page = await opened(answerWith([book]))
    page.server.answer = ({ q }) => new Promise((resolve) => (waiting[q!] = resolve))

    await page.typed('old')
    await pause()
    await page.typed('new')
    await pause()
    // What is listed meanwhile still says what it is.
    expect(page.status()).toBe('1 entry')

    waiting.new!(Response.json(pageOf([titled('New')])))
    await flushPromises()
    waiting.old!(Response.json(pageOf([titled('Old')])))
    await flushPromises()

    expect(titlesOf(page)).toEqual(['New'])
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened(answerWith([book]))
    page.server.signedIn = false
    page.server.answer = () => problem(401, 'unauthenticated')

    await page.typed('care')
    await pause()

    expect(page.router.currentRoute.value.name).toBe('sign-in')
    expect(page.router.currentRoute.value.query).toEqual({ redirect: '/library?q=care' })
  })
})

describe('Library page without results', () => {
  it('says that it loads until the first answer', async () => {
    const page = await opened(() => new Promise(() => {}))
    vi.advanceTimersByTime(100)
    await flushPromises()

    expect(page.wrapper.text()).toContain('Loading the Library…')
    expect(page.field.exists()).toBe(true)
    expect(page.wrapper.find('h3').exists()).toBe(false)
  })

  it('says that loading failed, and tries again', async () => {
    const page = await opened(() => problem(500, 'internal_error'))
    expect(page.wrapper.get('[role="alert"]').text()).toBe('The Library could not be loaded.')

    page.server.answer = answerWith([book])
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(titlesOf(page)).toEqual(['Guitar Care at Home'])
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('shows no results of other words when a search fails', async () => {
    const page = await opened(answerWith([book]))
    page.server.answer = () => problem(500, 'internal_error')

    await page.typed('care')
    await pause()

    expect(page.rows()).toEqual([])
    expect(page.wrapper.get('[role="alert"]').text()).toBe('The Library could not be loaded.')
  })

  it('shows why the server refuses the words, which no other try can help', async () => {
    const page = await opened(() =>
      problemWithFields([{ field: 'q', message: 'Must be at most 200 characters.' }]),
    )

    expect(page.wrapper.get('[role="alert"]').text()).toBe('Must be at most 200 characters.')
    expect(page.wrapper.find('[data-action="retry"]').exists()).toBe(false)
  })

  it('says to a user without a library that an administrator connects folders', async () => {
    const page = await opened(answerWith([], { has_libraries: false }))

    expect(page.wrapper.get('h3').text()).toBe('No library yet')
    expect(page.wrapper.text()).toContain('An administrator connects folders')
    expect(page.wrapper.find('a').exists()).toBe(false)
    expect(page.status()).toBe('No library yet')
  })

  it('leads an administrator without a library to where folders are connected', async () => {
    const { wrapper } = await opened(answerWith([], { has_libraries: false }), { isAdmin: true })

    const link = wrapper.get('a')
    expect(link.text()).toBe('Connect a folder')
    expect(link.attributes('href')).toBe('/settings/admin/libraries')
  })

  it('says that a library may still be read', async () => {
    const { wrapper } = await opened(answerWith([]))

    expect(wrapper.get('h3').text()).toBe('Nothing in the Library yet')
    expect(wrapper.text()).toContain('may still be reading')
  })

  it('says that nothing was found for the words', async () => {
    const page = await opened(answerWith([]), { path: '/library?q=zither' })

    expect(page.wrapper.get('h3').text()).toBe('Nothing found for “zither”')
    expect(page.status()).toBe('Nothing found for “zither”')
    expect(button(page, 'Search all kinds')).toBeUndefined()
  })

  it.each([
    ['/library?q=care&kind=tab', 'No tabs found for “care”', 'Search all kinds', '/library?q=care'],
    ['/library?kind=tab', 'No tabs in the Library', 'Show all kinds', '/library'],
  ])('names the kind on %s, and leads back to all of them', async (path, title, back, address) => {
    const page = await opened(({ kind }) => Response.json(pageOf(kind ? [] : [book])), { path })
    expect(page.wrapper.get('h3').text()).toBe(title)

    await button(page, back)!.trigger('click')
    await flushPromises()

    expect(page.address()).toBe(address)
    expect(titlesOf(page)).toEqual(['Guitar Care at Home'])
    // The button is gone; the choice that it changed has the focus.
    expect(document.activeElement).toBe(page.kinds.element)
  })
})

describe('further results', () => {
  const first = pageOf([titled('One'), titled('Two')], { next_cursor: 'after-two' })

  it('are added below, and the focus goes to the first of them when there are no more', async () => {
    const page = await opened(
      ({ cursor }) => Response.json(cursor ? pageOf([titled('Three'), titled('Four')]) : first),
      { path: '/library?q=care&kind=book' },
    )
    expect(page.status()).toBe('The first 2 books for “care”')
    const more = button(page, 'Show more')!
    ;(more.element as HTMLElement).focus()

    await more.trigger('click')
    await flushPromises()

    expect(page.asked.at(-1)).toEqual({ q: 'care', kind: 'book', cursor: 'after-two' })
    expect(titlesOf(page)).toEqual(['One', 'Two', 'Three', 'Four'])
    expect(page.status()).toBe('4 books for “care”')
    expect(button(page, 'Show more')).toBeUndefined()
    expect(document.activeElement?.textContent).toContain('Three')
  })

  it('leave the focus on the button while there are more', async () => {
    const page = await opened(() => Response.json(first))
    const more = button(page, 'Show more')!
    ;(more.element as HTMLElement).focus()

    await more.trigger('click')
    expect(more.attributes('aria-disabled')).toBe('true')
    await flushPromises()

    expect(page.rows()).toHaveLength(4)
    expect(document.activeElement).toBe(more.element)
  })

  it('that fail to load are said so, and the button tries again', async () => {
    const page = await opened(() => Response.json(first))
    page.server.answer = () => problem(500, 'internal_error')

    await button(page, 'Show more')!.trigger('click')
    await flushPromises()
    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'The next results could not be loaded. Try again.',
    )
    expect(titlesOf(page)).toEqual(['One', 'Two'])

    page.server.answer = answerWith([titled('Three')])
    await button(page, 'Show more')!.trigger('click')
    await flushPromises()
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(titlesOf(page)).toEqual(['One', 'Two', 'Three'])
  })

  it('of other words are dropped when they come late', async () => {
    let late: (response: Response) => void = () => {}
    const page = await opened(({ q, cursor }) => {
      if (cursor) {
        return new Promise((resolve) => (late = resolve))
      }

      return Response.json(q ? pageOf([titled('New')]) : first)
    })
    await button(page, 'Show more')!.trigger('click')
    await page.typed('new')
    await pause()

    late(Response.json(pageOf([titled('Three')])))
    await flushPromises()

    expect(titlesOf(page)).toEqual(['New'])
  })
})
