import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import type { components } from '../api/schema'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { installMediaStub } from '../testing/mediaStub'
import { expectNewLook } from '../testing/newLook'

// The search over everything that the user may see (003/US1, 003/FR-018 to 003/FR-021), and the paper
// books that are added by hand (003/FR-030).

type Result = components['schemas']['LibrarySearchResult']
type ResultPage = components['schemas']['LibraryResultPage']

const book: Result = {
  entry_id: '00000000-0000-4000-8000-000000000001',
  kind: 'book',
  title: 'Guitar Care at Home',
  person: 'Jane Example',
  guessed: false,
  shared: false,
  missing: false,
  reason: null,
  file: null,
  single_file: null,
  songs: [],
}

const titled = (title: string, more: Partial<Result> = {}): Result => ({ ...book, title, ...more })

const pageOf = (results: Result[], more: Partial<ResultPage> = {}): ResultPage => ({
  results,
  next_cursor: null,
  has_libraries: true,
  unreachable_libraries: [],
  ...more,
})

type Written = components['schemas']['PaperBookWrite']
type Answer = (asked: Record<string, string>) => Response | Promise<Response>

// answerWith answers every request with the same page.
const answerWith =
  (...page: Parameters<typeof pageOf>): Answer =>
  () =>
    Response.json(pageOf(...page))

// opened mounts the application's router view at path. asked holds the query of each search, in order.
// added holds the paper books that were sent.
async function opened(answer: Answer, { path = '/library', isAdmin = false } = {}) {
  const server = {
    answer,
    add: (): Response | Promise<Response> => Response.json({}, { status: 201 }),
    signedIn: true,
  }
  const asked: Record<string, string>[] = []
  const added: Written[] = []
  const toasts = createToasts()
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
    'POST /api/v1/library/entries': async (request) => {
      added.push((await request.clone().json()) as Written)

      return server.add()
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
        [toastsKey as symbol]: toasts,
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
    added,
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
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

let media: ReturnType<typeof installMediaStub>
beforeEach(() => {
  media = installMediaStub()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})

enableAutoUnmount(afterEach)

afterEach(() => {
  media.restore()
  vi.useRealTimers()
  document.body.innerHTML = ''
})

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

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

  it('leads from the title of an entry to its page, and nowhere from a file without one', async () => {
    const { wrapper } = await opened(
      answerWith([book, titled('no entry', { entry_id: null, kind: 'other' })]),
    )

    const titles = wrapper.findAll('[data-results] [data-title]')
    const link = titles[0]!.get('a')
    expect(link.text()).toBe('Guitar Care at Home')
    expect(link.attributes('href')).toBe(`/library/entries/${book.entry_id}`)
    expect(link.classes()).toContain('min-h-11')
    expect(titles[1]!.find('a').exists()).toBe(false)
  })

  it('plays, opens or downloads a result that is one file, in its row', async () => {
    const single = (name: string, opens_as: 'audio' | 'pdf' | 'download') => ({
      single_file: { id: name, name, opens_as },
    })
    const { wrapper } = await opened(
      answerWith([
        book,
        titled('Slow Drill', { kind: 'track', ...single('drill.mp3', 'audio') }),
        titled('Sheet', { kind: 'document', ...single('sheet.pdf', 'pdf') }),
        titled('no entry', {
          entry_id: null,
          kind: 'other',
          ...single('no entry.zip', 'download'),
        }),
      ]),
    )
    const rows = wrapper.findAll('[data-results] > li')
    const controls = rows.map((row) =>
      row.findAll('[data-file] a, [data-file] button').map((one) => one.attributes('aria-label')),
    )
    expect(controls).toEqual([
      [],
      ['Play drill.mp3', 'Download drill.mp3'],
      ['Open sheet.pdf in a new tab', 'Download sheet.pdf'],
      ['Download no entry.zip'],
    ])
    expect(rows[1]!.get('[data-title] a').text()).toBe('Slow Drill')

    const play = rows[1]!.get<HTMLElement>('[aria-label="Play drill.mp3"]')
    expect(play.text()).toBe('Play')
    play.element.focus()
    await play.trigger('click')

    const player = wrapper.get('section[aria-label="Player"]')
    expect(player.get('audio').attributes('src')).toBe('/api/v1/library/files/drill.mp3/content')
    expect(media.play).toHaveBeenCalledTimes(1)
    expect(player.text()).not.toContain('Next')
    expect(rows[1]!.text()).toContain('In the player')
    expectNewLook(wrapper)

    const close = player.get<HTMLElement>('[aria-label="Close the player"]')
    close.element.focus()
    await close.trigger('click')
    await flushPromises()
    expect(wrapper.find('audio').exists()).toBe(false)
    expect(document.activeElement).toBe(play.element)
  })

  it('marks an entry whose files are all missing, which can still be opened', async () => {
    const page = await opened(answerWith([titled('Gone', { missing: true }), titled('Here')]))

    const [gone, here] = page.wrapper.findAll('[data-results] > li')
    expect(gone!.text()).toContain('Missing')
    expect(gone!.find('a').attributes('href')).toBe(`/library/entries/${book.entry_id}`)
    expect(gone!.find('[data-file]').exists()).toBe(false)
    expect(here!.text()).not.toContain('Missing')
  })

  it('has a line for each library that cannot be reached, with its last good reading', async () => {
    const at = '2026-12-01T09:30:00Z'
    const page = await opened(
      answerWith([titled('One')], {
        unreachable_libraries: [
          { name: 'Disk', last_read_at: at },
          { name: 'New disk', last_read_at: null },
        ],
      }),
    )

    const lines = page.wrapper.findAll('[data-unreachable]')
    expect(lines.map((line) => line.text().replace(/\s+/g, ' '))).toEqual([
      expect.stringMatching(
        /^The library Disk cannot be reached at the moment\. Its last good reading was on .*2026.*\.$/,
      ),
      'The library New disk cannot be reached at the moment. It has not been read yet.',
    ])
    expect(lines[0]!.get('time').attributes('datetime')).toBe(at)
    expect(titlesOf(page)).toEqual(['One'])

    const well = await opened(answerWith([titled('One')]))
    expect(well.wrapper.find('[data-unreachable]').exists()).toBe(false)
  })

  it('goes on playing while other words are searched', async () => {
    const page = await opened(
      answerWith([
        titled('Drill', { single_file: { id: 'drill', name: 'drill.mp3', opens_as: 'audio' } }),
      ]),
    )
    await page.wrapper.get('[aria-label="Play drill.mp3"]').trigger('click')
    const audio = page.wrapper.get('audio').element

    page.server.answer = answerWith([book])
    await page.typed('guitar')
    await pause()

    expect(page.rows()).toHaveLength(1)
    expect(page.wrapper.get('audio').element).toBe(audio)
    expect(media.play).toHaveBeenCalledTimes(1)
  })

  it('says why a result matched where that cannot be seen, and what is guessed or shared', async () => {
    const path = 'Books/Jane Example - Guitar Care at Home/humidity chart.pdf'
    const { rows, wrapper } = await opened(
      answerWith([
        titled('By name', { reason: 'name' }),
        titled('By file', {
          reason: 'file',
          file: { id: '00000000-0000-4000-8000-000000000002', path, kind: 'document' },
        }),
        titled('By description', { reason: 'description', guessed: true, shared: true }),
        titled('no entry', {
          entry_id: null,
          kind: 'other',
          person: '',
          guessed: true,
          reason: 'file',
          file: { id: '00000000-0000-4000-8000-000000000003', path: 'no entry.zip', kind: 'other' },
        }),
      ]),
      { path: '/library?q=something' },
    )

    expect(rows()[0]).toMatch(/^Book\s*By name\s*Jane Example$/)
    expect(rows()[1]).toContain(`Found in the file ${path}`)
    expect(rows()[2]).toContain('Found in the description.')
    expect(rows()[2]).toContain('Guessed from the name')
    const badges = wrapper.findAll('[data-results] > li').map((row) => row.find('[data-shared]'))
    expect(badges.map((badge) => badge.exists())).toEqual([false, false, true, false])
    expect(badges[2]!.text()).toBe('Shared')
    expect(badges[2]!.element.previousElementSibling?.textContent).toBe('Book')
    // The title of a file without an entry is its name, unless the file says one.
    expect(rows()[3]).toMatch(
      /^File\s*no entry\s*Found in the file no entry.zip\s*Guessed from the name$/,
    )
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
      problemWithFields([{ field: 'q', message: 'Use at most 200 characters.' }]),
    )

    // At the field, like every refused text, and read out.
    const [error] = page.field.attributes('aria-describedby')!.split(' ')
    expect(page.wrapper.get(`[id="${error}"]`).text()).toBe('Use at most 200 characters.')
    expect(page.field.attributes('aria-invalid')).toBe('true')
    expect(page.status()).toBe('Use at most 200 characters.')
    expect(page.wrapper.find('[data-load-failure]').exists()).toBe(false)
    expect(page.wrapper.text()).not.toContain('Loading')

    page.server.answer = answerWith([book])
    await page.typed('care')
    await pause()
    expect(page.field.attributes('aria-invalid')).toBeUndefined()
    expect(page.wrapper.find(`[id="${error}"]`).exists()).toBe(false)
    expect(titlesOf(page)).toEqual(['Guitar Care at Home'])
  })

  it('tells a second failure anew', async () => {
    const page = await opened(() => problem(500, 'internal_error'))
    const words = page.wrapper.get('[role="alert"] > *').element

    await page.typed('care')
    await pause()

    const again = page.wrapper.get('[role="alert"] > *')
    expect(again.text()).toBe('The Library could not be loaded.')
    expect(again.element).not.toBe(words)
  })

  it('says to a user without a library that an administrator connects folders', async () => {
    const page = await opened(answerWith([], { has_libraries: false }))

    expect(page.wrapper.get('h3').text()).toBe('No library yet')
    expect(page.wrapper.text()).toContain('An administrator connects folders')
    expect(page.wrapper.find('a').exists()).toBe(false)
    expect(page.status()).toBe('No library yet')
    expect(page.wrapper.get('[data-empty-action]').text()).toBe('Add a paper book')
  })

  it.each([
    ['/library?q=zither', 'Nothing found for “zither”'],
    ['/library?kind=tab', 'No tabs in the Library'],
    ['/library?q=zither&kind=tab', 'No tabs found for “zither”'],
  ])('says on %s that nothing is found, also without a library', async (path, title) => {
    const page = await opened(answerWith([], { has_libraries: false }), { path })

    expect(page.wrapper.get('h3').text()).toBe(title)
    expect(page.wrapper.text()).not.toContain('reading your folders')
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
    expect(wrapper.get('[data-empty-action]').text()).toBe('Add a paper book')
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

describe('adding a paper book', () => {
  const none = answerWith([], { has_libraries: false })
  const dialog = ({ wrapper }: Page) => wrapper.get('dialog[open]')
  const isOpen = ({ wrapper }: Page) => wrapper.find('dialog[open]').exists()
  const text = (page: Page, name: string) =>
    dialog(page).get<HTMLInputElement | HTMLTextAreaElement>(`[name="${name}"]`)

  // openedForm opens the dialog with the button named so that comes last: that of the empty page, if it has one.
  async function openedForm(answer: Answer) {
    const page = await opened(answer)
    const opener = page.wrapper.findAll('button').filter((b) => b.text() === 'Add a paper book')
    ;(opener.at(-1)!.element as HTMLElement).focus()
    await opener.at(-1)!.trigger('click')
    await flushPromises()

    return page
  }

  const submit = async (page: Page) => {
    await dialog(page).get('form').trigger('submit')
    await flushPromises()
  }

  it('sends the texts, closes, lists the book and says so', async () => {
    const page = await openedForm(none)
    expect(dialog(page).get('h2').text()).toBe('Add a paper book')
    expect(document.activeElement).toBe(text(page, 'title').element)
    expectNewLook(page.wrapper)
    await text(page, 'title').setValue('Kitchen Table Chords')
    await text(page, 'person').setValue('Jane Example')
    await text(page, 'description').setValue('First line\nSecond line')

    page.server.answer = answerWith([titled('Kitchen Table Chords')], { has_libraries: false })
    await submit(page)

    expect(page.added).toEqual([
      {
        title: 'Kitchen Table Chords',
        person: 'Jane Example',
        description: 'First line\nSecond line',
      },
    ])
    expect(isOpen(page)).toBe(false)
    expect(titlesOf(page)).toEqual(['Kitchen Table Chords'])
    expect(page.messages()).toEqual(['success: The book is added.'])
    // The button of the empty page is gone; the one that stays has the focus.
    expect(document.activeElement).toBe(button(page, 'Add a paper book')!.element)
  })

  it('sends one book for two presses', async () => {
    const page = await openedForm(none)
    let answer: (response: Response) => void = () => {}
    page.server.add = () => new Promise((resolve) => (answer = resolve))
    await text(page, 'title').setValue('Scales')

    await submit(page)
    await submit(page)
    expect(page.added).toHaveLength(1)
    expect(text(page, 'description').attributes('readonly')).toBeDefined()

    answer(Response.json({}, { status: 201 }))
    await flushPromises()
    expect(isOpen(page)).toBe(false)
  })

  it('shows what is wrong at the fields, with the focus on the first, and keeps the texts', async () => {
    const page = await openedForm(answerWith([book]))
    page.server.add = () =>
      problemWithFields(
        [
          { field: 'description', message: 'Use at most 5000 characters.' },
          { field: 'person', message: 'Use at most 300 characters.' },
        ],
        422,
        'invalid_entry',
      )
    await text(page, 'title').setValue('Scales')
    await submit(page)

    for (const [name, message] of [
      ['person', 'Use at most 300 characters.'],
      ['description', 'Use at most 5000 characters.'],
    ] as const) {
      const field = text(page, name)
      expect(field.attributes('aria-invalid')).toBe('true')
      const [error] = field.attributes('aria-describedby')!.split(' ')
      expect(dialog(page).get(`[id="${error}"]`).text()).toBe(message)
    }
    expect(document.activeElement).toBe(text(page, 'person').element)
    expect(text(page, 'title').element.value).toBe('Scales')
    expect(text(page, 'title').attributes('aria-invalid')).toBeUndefined()
  })

  it('says why it failed above the form', async () => {
    const page = await openedForm(answerWith([book]))
    page.server.add = () => problem(500, 'internal_error')
    await submit(page)

    expect(dialog(page).get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(page.messages()).toEqual([])
  })

  it('tells a refusal in a toast when the dialog was closed, and starts empty the next time', async () => {
    const page = await openedForm(answerWith([book]))
    let answer: (response: Response) => void = () => {}
    page.server.add = () => new Promise((resolve) => (answer = resolve))
    await text(page, 'title').setValue('Scales')
    await submit(page)
    await dialog(page).get('button[aria-label="Close"]').trigger('click')

    answer(problem(500, 'internal_error'))
    await flushPromises()
    expect(page.messages()).toEqual([
      'error: Adding the book failed. Something went wrong on the server. Try again.',
    ])

    await button(page, 'Add a paper book')!.trigger('click')
    await flushPromises()
    expect(text(page, 'title').element.value).toBe('')
    expect(dialog(page).find('[role="alert"]').exists()).toBe(false)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await openedForm(answerWith([book]))
    page.server.signedIn = false
    page.server.add = () => problem(401, 'unauthenticated')
    await submit(page)

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })
})
