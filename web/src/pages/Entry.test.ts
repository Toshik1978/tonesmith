import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import type { components } from '../api/schema'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createUnsorted, unsortedKey } from '../composables/useUnsorted'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { installMediaStub } from '../testing/mediaStub'
import { expectNewLook } from '../testing/newLook'

// The page of an entry: how a book is read, what came with it, and what its user can change (003/US2, 003/FR-017 and
// 003/FR-030), what is missing of it or out of reach (003/US5, 003/FR-009), an entry that everyone sees (003/US6), and
// the songs that have it, of which its user can make one or choose another (004/US4, 004/FR-005).

type Entry = components['schemas']['LibraryEntry']
type Song = components['schemas']['Song']
type SongSummary = components['schemas']['SongSummary']
type File = components['schemas']['LibraryEntryFile']
type Folder = components['schemas']['LibraryEntryFolder']
type Place = components['schemas']['LibraryEntryPlace']

const id = '00000000-0000-4000-8000-000000000001'
const otherId = '00000000-0000-4000-8000-000000000002'

const book: Entry = {
  id,
  kind: 'book',
  title: 'Guitar Care at Home',
  person: 'Jane Example',
  description: '',
  read: { kind: 'book', title: 'Guitar Care at Home', person: 'Jane Example', description: '' },
  corrected: [],
  guessed: false,
  shared: false,
  by_hand: false,
  paper: false,
  own_paper: false,
  folders: [],
  unreachable_libraries: [],
  songs: [],
}

const byHand: Entry = {
  ...book,
  title: 'Kitchen Table Chords',
  description: 'First line\nSecond line',
  by_hand: true,
  paper: true,
  own_paper: true,
}

const file = (name: string, more: Partial<File> = {}): File => ({
  id: name,
  name,
  kind: 'track',
  size: 4_200_000,
  title: '',
  tuning: '',
  missing: false,
  missing_since: null,
  reads_book: false,
  opens_as: 'audio',
  ...more,
})

const lost = (name: string, missing_since: string, more: Partial<File> = {}): File =>
  file(name, { ...more, missing: true, missing_since })

const folder = (path: string, files: File[], library = 'Guitar'): Folder => ({
  library_id: otherId,
  library,
  path_in_library: path,
  path,
  files,
  places: [],
})

const pdf = file('Guitar Care.pdf', { kind: 'document', reads_book: true, opens_as: 'pdf' })

const longRoad = { id: 'road', title: 'Long Road', artist: 'The Placeholders' }
const blueDoor = { id: 'door', title: 'Blue Door', artist: '' }

const songOf = (name: typeof longRoad): Song => ({
  ...name,
  entries: [],
  links: [],
  missing: [],
  add_to: [],
  unreachable_libraries: [],
})

type Answer = () => Response | Promise<Response>

const answerWith =
  (entry: Entry): Answer =>
  () =>
    Response.json(entry)

// opened opens the page of the entry id in the application's router. sent holds what was asked to change, in order.
async function opened(answer: Answer, { isAdmin = false, path = `/library/entries/${id}` } = {}) {
  const server = {
    answer,
    other: answerWith({ ...book, id: otherId, title: 'Another Book' }) as Answer,
    change: (() => Response.json({})) as Answer,
    remove: (() => new Response(null, { status: 204 })) as Answer,
    decide: (() => new Response(null, { status: 204 })) as Answer,
    // The songs of the user, what they were asked for, and the answers to a new one and to what a song gets.
    songs: [longRoad, blueDoor].map((one) => ({ ...one, has: [] })) as SongSummary[],
    moreSongs: null as string | null,
    searched: [] as (string | null)[],
    make: (() => Response.json(songOf(longRoad), { status: 201 })) as Answer,
    attach: (() => Response.json(songOf(longRoad))) as Answer,
    signedIn: true,
  }
  const sent: unknown[] = []
  const attach = (song: string, entry: string) => async (request: Request) => {
    sent.push({ song, entry, body: await request.json() })

    return server.attach()
  }
  const toasts = createToasts()
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      server.signedIn ? meResponse({ is_admin: isAdmin }) : problem(401, 'unauthenticated'),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/library/entries': () =>
      Response.json({ results: [], has_libraries: true, unreachable_libraries: [] }),
    'GET /api/v1/library/entries/no-id': () => problem(400, 'invalid_request'),
    [`GET /api/v1/library/entries/${id}`]: () => server.answer(),
    [`GET /api/v1/library/entries/${otherId}`]: () => server.other(),
    [`PATCH /api/v1/library/entries/${id}`]: async (request) => {
      sent.push(await request.clone().json())

      return server.change()
    },
    'GET /api/v1/songs': (request) => {
      server.searched.push(new URL(request.url).searchParams.get('q'))

      return Response.json({ songs: server.songs, next_cursor: server.moreSongs, add_to: [] })
    },
    'POST /api/v1/songs': async (request) => {
      sent.push(await request.json())

      return server.make()
    },
    'GET /api/v1/songs/road': () => Response.json(songOf(longRoad)),
    'GET /api/v1/me/search-sites': () => Response.json({ sites: [] }),
    [`PUT /api/v1/songs/road/entries/${id}`]: attach('road', id),
    [`PUT /api/v1/songs/door/entries/${id}`]: attach('door', id),
    'GET /api/v1/library/unsorted': () =>
      Response.json({ items: [], next_cursor: null, total: 7, libraries: 1 }),
    'PUT /api/v1/library/placements': async (request) => {
      sent.push(await request.clone().json())

      return server.decide()
    },
    'DELETE /api/v1/library/placements': (request) => {
      sent.push(Object.fromEntries(new URL(request.url).searchParams))

      return server.decide()
    },
    [`DELETE /api/v1/library/entries/${id}`]: () => {
      sent.push('delete')

      return server.remove()
    },
  })
  const unsorted = createUnsorted()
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
        [unsortedKey as symbol]: unsorted,
      },
    },
  })
  await flushPromises()

  return {
    wrapper,
    router,
    server,
    sent,
    unsorted,
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    text: () => wrapper.text().replace(/\s+/g, ' '),
    // section is the part of the page with this title.
    section: (title: string) =>
      wrapper.findAll('section section').find((part) => part.find('h3').text() === title),
    button: (name: string) => wrapper.findAll('button').find((found) => found.text() === name),
    paperCopy: () => wrapper.find<HTMLInputElement>('input[type="checkbox"]'),
  }
}

type Page = Awaited<ReturnType<typeof opened>>
type Part = NonNullable<ReturnType<Page['section']>>

const names = (part: Part | undefined) =>
  part!.findAll('[data-file-name]').map((name) => name.text())
const press = async (page: Page, name: string) => {
  const button = page.button(name)!
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()
}
const confirm = async ({ wrapper }: Page) => {
  await wrapper.get('[role="alertdialog"] button:last-child').trigger('click')
  await flushPromises()
}
const tick = async (page: Page, checked: boolean) => {
  await page.paperCopy().setValue(checked)
  await flushPromises()
}

let media: ReturnType<typeof installMediaStub>
beforeEach(() => {
  media = installMediaStub()
})
enableAutoUnmount(afterEach)
afterEach(() => {
  media.restore()
  document.body.innerHTML = ''
})

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

describe('the page of an entry', () => {
  it('says what it is, whose, what it is about, and what is guessed or shared', async () => {
    const page = await opened(
      answerWith({ ...byHand, by_hand: false, guessed: true, shared: true }),
    )

    expect(page.wrapper.get('h2').text()).toBe('Kitchen Table Chords')
    expect(page.wrapper.get('[data-kind]').text()).toBe('Book')
    expect(page.wrapper.get('[data-kind]').classes()).toContain('bg-kind-book')
    expect(page.text()).toContain('Jane Example')
    expect(page.text()).toContain('Guessed from the name')
    const badge = page.wrapper.get('[data-shared]')
    expect(badge.text()).toBe('Shared')
    expect(badge.element.previousElementSibling).toBe(page.wrapper.get('[data-kind]').element)
    const description = page.wrapper.get('[data-description]')
    expect(description.element.textContent).toBe('First line\nSecond line')
    expect(description.classes()).toContain('whitespace-pre-line')
    expectNewLook(page.wrapper)
  })

  it('leaves out what is not known', async () => {
    const page = await opened(answerWith({ ...book, person: '' }))

    expect(page.wrapper.find('[data-description]').exists()).toBe(false)
    expect(page.text()).not.toContain('Guessed')
    expect(page.wrapper.find('[data-shared]').exists()).toBe(false)
    expect(page.section('What came with it')).toBeUndefined()
  })

  it('tells the files that a book is read with from what came with it', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('', [pdf, file('Cover notes.txt', { kind: 'other' })]),
          folder('CD', [file('01.mp3'), file('Book.epub', { kind: 'ebook', reads_book: true })]),
        ],
      }),
    )

    const reading = page.section('How to read it')
    expect(names(reading)).toEqual(['Guitar Care.pdf', 'Book.epub'])
    expect(reading!.text()).not.toContain('On paper')
    // Where the other one is found.
    expect(reading!.findAll('li')[1]!.text()).toContain('CD')
    expect(names(page.section('What came with it'))).toEqual(['Cover notes.txt', '01.mp3'])
  })

  it.each([
    ['without a file to read it', { paper: true }, []],
    ['of which the user owns a copy', { paper: true, own_paper: true }, ['Guitar Care.pdf']],
  ])('says that a book %s is on paper', async (_, more, files) => {
    const page = await opened(
      answerWith({ ...book, ...more, folders: files.length ? [folder('', [pdf])] : [] }),
    )

    expect(page.section('How to read it')!.text()).toContain('On paper')
    expect(names(page.section('How to read it'))).toEqual(files)
  })

  it('has the files of a course in one part', async () => {
    const page = await opened(
      answerWith({ ...book, kind: 'course', folders: [folder('', [file('01.mp4')])] }),
    )

    expect(page.wrapper.findAll('h3').map((title) => title.text())).toEqual(['Files', 'Songs'])
    expect(names(page.section('Files'))).toEqual(['01.mp4'])
    expect(page.paperCopy().exists()).toBe(false)
  })

  it('has the file of a tab with its size, its tuning and what it calls itself', async () => {
    const page = await opened(
      answerWith({
        ...book,
        kind: 'tab',
        folders: [
          folder('', [
            file('sb_01.gp', { kind: 'tab', title: 'Slow Blues', tuning: 'E A D G B E' }),
          ]),
        ],
      }),
    )

    const row = page.section('File')!.get('li').text()
    expect(row).toMatch(/^sb_01\.gp/)
    expect(row).toContain('Title: Slow Blues')
    expect(row).toContain('Tuning: E A D G B E')
    expect(row).toContain('4.2 MB')
    expect(row).not.toContain('Missing')
  })

  it('does not repeat a title that the name of the file has, and marks a missing file', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('', [
            file('01 First steps.mp3', { title: 'First Steps', size: 12 }),
            lost('02.mp3', '2026-12-01T09:30:00Z', { size: 34_567 }),
          ]),
        ],
      }),
    )

    const rows = page.section('What came with it')!.findAll('li')
    expect(rows[0]!.text()).not.toContain('Title')
    expect(rows[0]!.text()).toContain('12 bytes')
    expect(rows[1]!.text()).toContain('Missing')
    expect(rows[1]!.text()).toContain('35 kB')
  })
})

describe('the folders of an entry', () => {
  const details = (page: Page) => page.wrapper.findAll<HTMLDetailsElement>('details')

  it('open one at a time, below the files that are in none', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('CD 1', [file('01.mp3'), file('02.mp3')]),
          folder('CD 1/Extras', [file('03.mp3')]),
          folder('', [file('Contents.pdf')], 'Scans'),
        ],
      }),
    )

    expect(names(page.section('What came with it'))[0]).toBe('Contents.pdf')
    expect(details(page).map((one) => one.element.open)).toEqual([false, false])
    // The browser closes the others of the same name.
    const [first, second] = details(page).map((one) => one.attributes('name'))
    expect(first).toBeTruthy()
    expect(second).toBe(first)
    const summaries = details(page).map((one) => one.get('summary').text().replace(/\s+/g, ' '))
    expect(summaries[0]).toMatch(/^CD 1\s*Library Guitar\s*2 files$/)
    expect(summaries[1]).toMatch(/^CD 1\/Extras\s*Library Guitar\s*1 file$/)
  })

  it('are open from the start when there is only one', async () => {
    const page = await opened(
      answerWith({ ...book, folders: [folder('', [pdf]), folder('CD', [file('01.mp3')])] }),
    )

    expect(details(page).map((one) => one.element.open)).toEqual([true])
  })

  it('leave out one that has only what the book is read with', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('Book', [file('Care.epub', { reads_book: true })]),
          folder('CD', [file('01.mp3')]),
        ],
      }),
    )

    expect(details(page)).toHaveLength(1)
    expect(details(page)[0]!.text()).toContain('CD')
  })

  it('name their library only when the files come from more than one', async () => {
    const folders = [folder('', [file('a.mp3')]), folder('CD', [file('b.mp3')])]
    const one = await opened(answerWith({ ...book, folders }))
    expect(one.text()).not.toContain('Guitar ·')
    expect(one.section('What came with it')!.text()).not.toContain('Library')

    const two = await opened(
      answerWith({
        ...book,
        folders: [
          folder('', [pdf], 'E-books'),
          folder('', [file('a.mp3')], 'Discs'),
          folder('CD', [file('b.mp3')], 'Discs'),
        ],
      }),
    )
    expect(two.section('How to read it')!.text()).toContain('Library E-books')
    const rest = two.section('What came with it')!
    expect(rest.text().match(/Library Discs/g)).toHaveLength(2)
  })

  it('of two libraries with one name are all there', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('CD', [file('a.mp3')]),
          folder('CD', [file('b.mp3')]),
          folder('', [file('c.mp3')]),
          folder('', [file('d.mp3')]),
        ],
      }),
    )

    expect(names(page.section('What came with it'))).toEqual(['c.mp3', 'd.mp3', 'a.mp3', 'b.mp3'])
    expect(details(page)).toHaveLength(2)
  })
})

describe('the files of an entry', () => {
  const address = (name: string) => `/api/v1/library/files/${name}/content`
  const control = (page: Page, name: string) =>
    page.wrapper.findAll('[data-file-name]').find((found) => found.text() === name)!
  const player = (page: Page) => page.wrapper.find('section[aria-label="Player"]')
  const playing = (page: Page) => player(page).find('audio, video').attributes('src')
  const play = async (page: Page, name: string) => {
    const button = control(page, name)
    ;(button.element as HTMLElement).focus()
    await button.trigger('click')
    await flushPromises()
  }
  const pressIn = async (page: Page, name: string) => {
    const button = player(page).get<HTMLElement>(`[aria-label="${name}"]`)
    button.element.focus()
    await button.trigger('click')
    await flushPromises()
  }

  const course = {
    ...book,
    kind: 'course' as const,
    folders: [
      folder('CD 1', [
        file('01.mp3'),
        lost('02.mp3', '2026-12-01T09:30:00Z'),
        file('Notes.pdf', { opens_as: 'pdf' }),
        file('03.mp4', { opens_as: 'video' }),
        file('Tab.gp', { opens_as: 'download' }),
      ]),
      folder('CD 2', [file('04.mp3')]),
    ],
  }

  it('play, open or are downloaded by their names', async () => {
    const page = await opened(answerWith(course))

    expect(control(page, '01.mp3').element.tagName).toBe('BUTTON')
    expect(control(page, '01.mp3').attributes('aria-label')).toBe('Play 01.mp3')
    expect(control(page, '03.mp4').attributes('aria-label')).toBe('Play 03.mp4')
    expect(control(page, 'Notes.pdf').attributes()).toMatchObject({
      'aria-label': 'Open Notes.pdf in a new tab',
      href: address('Notes.pdf'),
      target: '_blank',
      rel: 'noopener',
    })
    expect(control(page, 'Tab.gp').attributes()).toMatchObject({
      'aria-label': 'Download Tab.gp',
      href: `${address('Tab.gp')}?download=true`,
    })
    expect(control(page, 'Tab.gp').attributes('download')).toBeDefined()

    // What plays or opens is downloaded beside its name; a missing file leads nowhere.
    const downloads = page.wrapper.findAll('a').filter((link) => link.text() === 'Download')
    expect(downloads.map((link) => link.attributes('href'))).toEqual(
      ['01.mp3', 'Notes.pdf', '03.mp4', '04.mp3'].map((name) => `${address(name)}?download=true`),
    )
    expect(control(page, '02.mp3').element.tagName).toBe('P')
    expect(player(page).exists()).toBe(false)
    expectNewLook(page.wrapper)
  })

  it('play one at a time, and the row says which', async () => {
    const page = await opened(answerWith(course))
    const marked = () =>
      page.wrapper.findAll('li').filter((row) => row.text().includes('In the player'))

    await play(page, '01.mp3')
    expect(playing(page)).toBe(address('01.mp3'))
    expect(media.play).toHaveBeenCalledTimes(1)
    expect(document.activeElement).toBe(control(page, '01.mp3').element)
    expect(marked()).toHaveLength(1)
    expect(control(page, '01.mp3').attributes('aria-current')).toBe('true')

    await play(page, '04.mp3')
    expect(page.wrapper.findAll('audio, video')).toHaveLength(1)
    expect(playing(page)).toBe(address('04.mp3'))
    expect(marked()).toHaveLength(1)
    expect(marked()[0]!.text()).toContain('04.mp3')
    expect(control(page, '01.mp3').attributes('aria-current')).toBeUndefined()
  })

  it('go on with the next of the same folder that plays and is there', async () => {
    const page = await opened(answerWith(course))
    await play(page, '01.mp3')

    await pressIn(page, 'Next: 03.mp4')

    expect(playing(page)).toBe(address('03.mp4'))
    expect(player(page).text()).not.toContain('Next')
  })

  it('lead by keyboard to the player, without the files between', async () => {
    const page = await opened(answerWith(course))
    await play(page, '01.mp3')

    await press(page, 'Go to the player')

    expect(player(page).element.contains(document.activeElement)).toBe(true)
  })

  it('get the focus back from the player that is closed', async () => {
    const page = await opened(answerWith(course))
    await play(page, '01.mp3')
    await pressIn(page, 'Next: 03.mp4')
    await pressIn(page, 'Close the player')

    expect(player(page).exists()).toBe(false)
    expect(document.activeElement).toBe(control(page, '03.mp4').element)
  })

  it('stop when the page goes on to another entry', async () => {
    const page = await opened(answerWith(course))
    page.server.other = answerWith({ ...course, id: otherId, title: 'Another Course' })
    await play(page, '01.mp3')

    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Another Course')
    expect(player(page).exists()).toBe(false)
  })
})

describe('an entry that cannot be shown', () => {
  it.each([
    ['that is not there', `/library/entries/${id}`],
    ['whose address is none', '/library/entries/no-id'],
  ])('%s is not found, with a way to the Library', async (_, path) => {
    const page = await opened(() => problem(404, 'not_found'), { path })

    expect(page.wrapper.get('h2').text()).toBe('Entry not found')
    expect(page.wrapper.find('[data-load-failure]').exists()).toBe(false)
    const link = page.wrapper.get('a')
    expect(link.text()).toBe('Go to the Library')
    expect(link.attributes('href')).toBe('/library')
  })

  it('is asked for again after a failure', async () => {
    const page = await opened(() => problem(500, 'internal_error'))
    expect(page.wrapper.get('[role="alert"]').text()).toBe('The entry could not be loaded.')

    page.server.answer = answerWith(book)
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened(answerWith(book))
    page.server.signedIn = false
    page.server.other = () => problem(401, 'unauthenticated')

    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })

  it('gives way to the next one, whatever answer comes last', async () => {
    const page = await opened(answerWith(book))
    let late: (response: Response) => void = () => {}
    page.server.other = () => new Promise((resolve) => (late = resolve))

    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()
    // Nothing of the entry before stands at the address of another.
    expect(page.text()).not.toContain('Guitar Care at Home')

    await page.router.push(`/library/entries/${id}`)
    await flushPromises()
    late(Response.json({ ...book, title: 'Another Book' }))
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Guitar Care at Home')
  })
})

describe('owning a paper copy', () => {
  const withFile = { ...book, folders: [folder('', [pdf])] }

  it('is said with one press, and shown as the server has it', async () => {
    const page = await opened(answerWith(withFile))
    const box = page.paperCopy()
    expect(box.element.labels![0]!.textContent!.trim()).toBe('I own a paper copy')
    expect(box.element.checked).toBe(false)

    // The answer to the change is what is shown: no second request could fail.
    page.server.answer = () => problem(500, 'internal_error')
    page.server.change = answerWith({ ...withFile, paper: true, own_paper: true })
    await tick(page, true)

    expect(page.sent).toEqual([{ own_paper: true }])
    expect(box.element.checked).toBe(true)
    expect(page.section('How to read it')!.text()).toContain('On paper')

    page.server.change = answerWith(withFile)
    await tick(page, false)
    expect(page.sent.at(-1)).toEqual({ own_paper: false })
    expect(page.section('How to read it')!.text()).not.toContain('On paper')
  })

  it('goes back when it was not saved, and says why', async () => {
    const page = await opened(answerWith(withFile))
    page.server.change = () => problem(500, 'internal_error')

    await tick(page, true)

    expect(page.paperCopy().element.checked).toBe(false)
    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
  })

  it('that is saved after the user went on to another entry does not bring the first one back', async () => {
    const page = await opened(answerWith(withFile))
    let late: (response: Response) => void = () => {}
    page.server.change = () => new Promise((resolve) => (late = resolve))
    await tick(page, true)
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    late(Response.json({ ...withFile, paper: true, own_paper: true }))
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Another Book')
  })

  it('that fails after the user went on to another entry is told in a toast', async () => {
    const page = await opened(answerWith(withFile))
    let late: (response: Response) => void = () => {}
    page.server.change = () => new Promise((resolve) => (late = resolve))
    await tick(page, true)
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    late(problem(500, 'internal_error'))
    await flushPromises()

    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(page.messages()).toEqual([
      'error: Saving that you own a paper copy failed. Something went wrong on the server. Try again.',
    ])
  })

  it.each([
    ['a book without a file to read, which is one on paper anyway', { folders: [] }, false],
    ['a shared book, to who is no administrator', { shared: true }, false],
    ['a shared book, to an administrator', { shared: true }, true],
  ])('is offered as fits for %s', async (_, more, isAdmin) => {
    const page = await opened(answerWith({ ...withFile, ...more }), { isAdmin })

    expect(page.paperCopy().exists()).toBe(isAdmin)
  })

  it.each([true, false])(
    'is described by who sees it when the book is shared: %s',
    async (shared) => {
      const page = await opened(answerWith({ ...withFile, shared }), { isAdmin: true })
      const description = page.paperCopy().attributes('aria-describedby')

      expect(description && document.getElementById(description)!.textContent!.trim()).toBe(
        shared ? 'Everyone sees this change.' : undefined,
      )
      expect(page.text().includes('Everyone sees this change.')).toBe(shared)
    },
  )
})

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const said = (time: string) => dateTime.format(new Date(time)).replace(/\s+/g, ' ')
const plain = (text: string) => text.replace(/\s+/g, ' ').trim()
const early = '2026-12-01T09:30:00Z'
const late = '2026-12-03T14:02:00Z'

describe('an entry with a missing file', () => {
  it('says at the file since when, and where it was last', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('Books/Care', [
            { ...pdf, missing: true, missing_since: early },
            file('01.mp3'),
            lost('02.mp3', late),
          ]),
          folder('', [lost('03.mp3', late)]),
        ],
      }),
    )

    const reading = page.section('How to read it')!.get('li')
    expect(plain(reading.text())).toContain(
      `Missing since ${said(early)} · Last at Books/Care/Guitar Care.pdf`,
    )
    expect(reading.get('time').attributes('datetime')).toBe(early)
    const rows = page.section('What came with it')!.findAll('li')
    const texts = rows.map((row) => plain(row.text()))
    expect(texts.find((text) => text.startsWith('01.mp3'))).not.toContain('Last at')
    expect(texts.find((text) => text.startsWith('02.mp3'))).toContain('Last at Books/Care/02.mp3')
    expect(texts.find((text) => text.startsWith('03.mp3'))).toContain('Last at 03.mp3')
    // What is there keeps the entry, and there is nothing to remove.
    expect(page.wrapper.find('[data-missing]').exists()).toBe(false)
    expect(page.button('Remove from the Library')).toBeUndefined()
  })
})

describe('an entry whose files are all missing', () => {
  const away: Entry = {
    ...book,
    corrected: ['title', 'person'],
    folders: [
      folder('Books/Care', [{ ...pdf, missing: true, missing_since: early }]),
      folder('Books/Care/CD', [lost('01.mp3', early), lost('02.mp3', late)]),
    ],
  }
  const box = (page: Page) => page.wrapper.get('[data-missing]')

  it('says so at the top, with where they were, and since when none is there', async () => {
    const page = await opened(answerWith(away))

    const text = plain(box(page).text())
    expect(text).toContain('None of its files was found at the last good reading.')
    expect(text).toContain(`Missing since ${said(late)}`)
    expect(text).toContain('comes back by itself')
    expect(
      box(page)
        .findAll('li')
        .map((place) => plain(place.text())),
    ).toEqual(['Books/Care/Guitar Care.pdf', 'Books/Care/CD, 2 files'])
    expect(page.button('Remove from the Library')).toBeDefined()
  })

  it('says it of a single file in the singular, with its library when there are several', async () => {
    const one = await opened(
      answerWith({ ...book, kind: 'track', folders: [folder('Tracks', [lost('1.mp3', early)])] }),
    )
    expect(plain(box(one).text())).toContain('Its file was not found at the last good reading.')
    expect(box(one).get('li').text()).toBe('Tracks/1.mp3')

    const several = await opened(
      answerWith({
        ...book,
        folders: [
          folder('A', [lost('1.mp3', early)]),
          { ...folder('A', [lost('1.mp3', early)], 'Disk'), library_id: id },
        ],
      }),
    )
    expect(
      box(several)
        .findAll('li')
        .map((place) => plain(place.text())),
    ).toEqual(['A/1.mp3 in the library Guitar', 'A/1.mp3 in the library Disk'])
  })

  it('is removed after a question that names the corrections, which leads to the Library', async () => {
    const page = await opened(answerWith(away))
    await press(page, 'Remove from the Library')
    const question = page.wrapper.get('[role="alertdialog"]')
    expect(question.get('h2').text()).toBe('Remove Guitar Care at Home?')
    expect(plain(question.text())).toContain(
      'What you changed goes with it, and cannot be brought back: the title and the author.',
    )
    expect(question.text()).not.toContain('decided')
    expect(page.sent).toEqual([])

    await confirm(page)

    expect(page.sent).toEqual(['delete'])
    expect(page.router.currentRoute.value.fullPath).toBe('/library')
    expect(page.messages()).toEqual(['success: Guitar Care at Home is removed.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('has no word about corrections in the question when there are none', async () => {
    const page = await opened(answerWith({ ...away, corrected: [] }))
    await press(page, 'Remove from the Library')

    expect(page.wrapper.get('[role="alertdialog"]').text()).not.toContain('What you changed')
  })

  it('stays when it could not be removed, and the box says why', async () => {
    const page = await opened(answerWith(away))
    page.server.remove = () => problem(409, 'entry_not_changeable', 'A file is there.')
    await press(page, 'Remove from the Library')
    await confirm(page)

    expect(box(page).get('[role="alert"]').text()).toBe('A file is there.')
    expect(document.activeElement).toBe(page.button('Remove from the Library')!.element)
  })

  it('is shown as it is now when its files came back meanwhile, and says why it stays', async () => {
    const page = await opened(answerWith(away))
    page.server.remove = () => problem(409, 'entry_not_changeable', 'A file is there.')
    await press(page, 'Remove from the Library')
    page.server.answer = answerWith({ ...away, folders: [folder('Books/Care', [pdf])] })
    await confirm(page)

    expect(page.wrapper.find('[data-missing]').exists()).toBe(false)
    expect(page.wrapper.get('[role="alert"]').text()).toBe('A file is there.')
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  const placedBy = (makes_entry: boolean, automatic = false) =>
    away.folders.map((one) => ({
      ...one,
      places: [
        {
          path: 'Books/Care',
          file_kind: null,
          makes_entry,
          decision: { path: 'Books', automatic },
        },
      ],
    }))
  const placed = placedBy(false)

  it('says of no join that a reading made that its user decided it', async () => {
    const page = await opened(answerWith({ ...away, folders: placedBy(false, true) }))
    await press(page, 'Remove from the Library')

    expect(page.wrapper.get('dialog[open][role="alertdialog"]').text()).not.toContain('decided')
  })

  it.each([
    ['a folder that was joined to a book', 'book', 'book', false, true],
    ['a folder that was joined to a tab that was corrected to a book', 'tab', 'book', false, true],
    ['a book that a decision made', 'book', 'book', true, true],
    ['a book that a decision made, corrected to a document', 'book', 'document', true, true],
    // The decision to keep files as single entries is about their folder, and stays.
    ['a tab kept as a single entry', 'tab', 'tab', true, false],
    ['a tab kept as a single entry, corrected to a book', 'tab', 'book', true, false],
  ] as const)('says whether a decision goes with %s', async (_, read, kind, made, goes) => {
    const page = await opened(
      answerWith({ ...away, kind, read: { ...book.read, kind: read }, folders: placedBy(made) }),
    )
    await press(page, 'Remove from the Library')

    expect(
      page.wrapper
        .get('dialog[open][role="alertdialog"]')
        .text()
        .includes('What you decided about its folders or files goes with it.'),
    ).toBe(goes)
  })

  it('that is shared goes for every user, whoever changed it', async () => {
    const page = await opened(answerWith({ ...away, shared: true, folders: placed }), {
      isAdmin: true,
    })
    await press(page, 'Remove from the Library')

    const question = plain(page.wrapper.get('dialog[open][role="alertdialog"]').text())
    expect(question).toContain('goes from the Library for every user')
    expect(question).toContain('What was changed in it goes with it')
    expect(question).toContain('What was decided about its folders or files goes with it.')
    expect(question).not.toMatch(/\byour?\b/i)
  })

  it.each([
    ['owns on paper', { own_paper: true, paper: true }, false],
    ['added by hand', { by_hand: true }, true],
  ])('is not missing as a whole when it is a book that its user %s', async (_, more, deletes) => {
    const page = await opened(answerWith({ ...away, ...more }))

    expect(page.wrapper.find('[data-missing]').exists()).toBe(false)
    expect(page.button('Remove from the Library')).toBeUndefined()
    expect(page.button('Delete') !== undefined).toBe(deletes)
    expect(plain(page.section('How to read it')!.text())).toContain(`Missing since ${said(early)}`)
  })

  it('is missing when it is no longer a book, whatever its user owned', async () => {
    const page = await opened(answerWith({ ...away, kind: 'course', own_paper: true }))

    expect(page.wrapper.find('[data-missing]').exists()).toBe(true)
  })

  it.each([
    [false, false],
    [true, true],
  ])('that is shared is removed by an administrator only: %s', async (isAdmin, offered) => {
    const page = await opened(answerWith({ ...away, shared: true }), { isAdmin })

    expect(box(page).text()).toContain('None of its files was found')
    expect(page.button('Remove from the Library') !== undefined).toBe(offered)
  })
})

describe('an entry in a library that cannot be reached', () => {
  it('says it once for that library, with the time of its last good reading', async () => {
    const page = await opened(
      answerWith({
        ...book,
        folders: [
          folder('', [file('01.mp3'), file('02.mp3')]),
          folder('', [file('03.mp3')], 'Disk'),
        ],
        unreachable_libraries: [{ name: 'Disk', last_read_at: early }],
      }),
    )

    const notes = page.wrapper.findAll('[data-unreachable]')
    expect(notes.map((note) => plain(note.text()))).toEqual([
      `The library Disk cannot be reached at the moment. Its last good reading was on ${said(early)}.`,
    ])
    expect(notes[0]!.get('time').attributes('datetime')).toBe(early)
    // Nothing is missing by that, and it can be tried.
    expect(page.text()).not.toContain('Missing')
    expect(page.wrapper.findAll('[aria-label^="Play "]')).toHaveLength(3)
    // Above the files.
    const [note, files] = [notes[0]!.element, page.section('What came with it')!.element]
    expect(note.compareDocumentPosition(files) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

describe('a book that was added by hand', () => {
  it('is changed in a form that starts with its texts', async () => {
    const page = await opened(answerWith(byHand))
    await press(page, 'Change')
    const dialog = page.wrapper.get('dialog[open]')
    expect(dialog.get('h2').text()).toBe('Change Kitchen Table Chords')
    await dialog.get('[name="title"]').setValue('Dining Table Chords')

    page.server.answer = answerWith({ ...byHand, title: 'Dining Table Chords' })
    await dialog.get('form').trigger('submit')
    await flushPromises()

    expect(page.sent).toEqual([
      { title: 'Dining Table Chords', person: byHand.person, description: byHand.description },
    ])
    expect(page.wrapper.get('h2').text()).toBe('Dining Table Chords')
    expect(page.messages()).toEqual(['success: The book is changed.'])
  })

  it('that is gone when it is changed is not found, with the focus on the way on', async () => {
    const page = await opened(answerWith(byHand))
    await press(page, 'Change')
    page.server.change = page.server.answer = () => problem(404, 'not_found', 'No such entry.')
    await page.wrapper.get('dialog[open] form').trigger('submit')
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Entry not found')
    expect(document.activeElement).toBe(page.wrapper.get('a').element)
  })

  it('closes its form when the page goes on to another entry', async () => {
    const page = await opened(answerWith(byHand))
    await press(page, 'Change')

    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
  })

  it('is deleted after a question, which leads back to the Library', async () => {
    const page = await opened(answerWith(byHand))
    await press(page, 'Delete')
    const question = page.wrapper.get('[role="alertdialog"]')
    expect(question.get('h2').text()).toBe('Delete Kitchen Table Chords?')
    expect(question.text()).toContain('cannot be undone')
    expect(question.text()).toContain('files')
    expect(question.text()).not.toContain('decided')
    expect(page.sent).toEqual([])

    await confirm(page)

    expect(page.sent).toEqual(['delete'])
    expect(page.router.currentRoute.value.fullPath).toBe('/library')
    expect(page.messages()).toEqual(['success: Kitchen Table Chords is deleted.'])
    // Files that were joined to it wait again.
    expect(page.unsorted.total.value).toBe(7)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it.each([
    [false, 'What you decided'],
    [true, 'What was decided'],
  ])('says what goes with what was joined to it, shared: %s', async (shared, decided) => {
    const joined = {
      ...folder('Discs/Kitchen', [file('1.mp3')]),
      places: [
        {
          path: 'Discs/Kitchen',
          file_kind: null,
          makes_entry: false,
          decision: { path: 'Discs/Kitchen', automatic: false },
        },
      ],
    }
    const page = await opened(answerWith({ ...byHand, shared, folders: [joined] }), {
      isAdmin: true,
    })
    await press(page, 'Delete')

    expect(plain(page.wrapper.get('dialog[open][role="alertdialog"]').text())).toContain(
      `${decided} about its folders or files goes with it, and what was joined to it is separated from it.`,
    )
  })

  it('stays when it could not be deleted, and the page says why', async () => {
    const page = await opened(answerWith(byHand))
    page.server.remove = () => problem(500, 'internal_error')
    await press(page, 'Delete')
    await confirm(page)

    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(page.router.currentRoute.value.name).toBe('library-entry')
    expect(page.messages()).toEqual([])
  })

  it('does not take the user away from where they went meanwhile', async () => {
    const page = await opened(answerWith(byHand))
    let late: (response: Response) => void = () => {}
    page.server.remove = () => new Promise((resolve) => (late = resolve))
    await press(page, 'Delete')
    await confirm(page)
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    late(new Response(null, { status: 204 }))
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Another Book')
    expect(page.messages()).toEqual(['success: Kitchen Table Chords is deleted.'])
  })

  it.each([
    ['one that was found in a library', { by_hand: false }, false, ['Change']],
    ['a shared one, to who is no administrator', { shared: true }, false, []],
    ['a shared one, to an administrator', { shared: true }, true, ['Change', 'Delete']],
  ])('alone can be deleted, and every other changed: %s', async (_, more, isAdmin, offered) => {
    const page = await opened(answerWith({ ...byHand, ...more }), { isAdmin })

    expect(['Change', 'Delete'].filter((name) => page.button(name))).toEqual(offered)
  })
})

// Corrections stay when the files are read again, and the user can go back to what the files say (003/FR-016).
describe('correcting an entry', () => {
  const read = { kind: 'book', title: 'gc_home', person: '', description: 'As read' } as const
  const plain: Entry = { ...book, ...read, read, folders: [folder('', [pdf])] }
  const mended: Entry = {
    ...plain,
    kind: 'course',
    title: 'Guitar Care at Home',
    person: 'Jane Example',
    corrected: ['kind', 'title', 'person'],
  }
  const form = (page: Page) => page.wrapper.get('dialog[open] form')
  const field = (page: Page, name: string) => form(page).get<HTMLInputElement>(`[name="${name}"]`)
  const save = async (page: Page) => {
    await form(page).trigger('submit')
    await flushPromises()
  }
  const useThis = (page: Page) =>
    form(page)
      .findAll('button')
      .filter((button) => button.text() === 'Use this')

  it.each([true, false])('says who sees it when the entry is shared: %s', async (shared) => {
    const page = await opened(answerWith({ ...plain, shared }), { isAdmin: true })
    await press(page, 'Change')

    expect(form(page).text().split('Everyone sees this change.')).toHaveLength(shared ? 2 : 1)
  })

  it('shows that the entry is gone when it is no longer shared', async () => {
    const page = await opened(answerWith({ ...plain, shared: true }), { isAdmin: true })
    page.server.change = page.server.answer = () => problem(404, 'not_found', 'No such entry.')
    await tick(page, true)

    expect(page.wrapper.get('h2').text()).toBe('Entry not found')
    expect(document.activeElement).toBe(page.wrapper.get('a').element)
  })

  it('sends only what was changed', async () => {
    const page = await opened(answerWith(plain))
    await press(page, 'Change')
    expect(page.wrapper.get('dialog[open] h2').text()).toBe('Change gc_home')
    expect(useThis(page)).toHaveLength(0)
    expect(document.activeElement).toBe(field(page, 'kind').element)
    await field(page, 'title').setValue('Guitar Care at Home')
    page.server.answer = answerWith({ ...plain, title: 'Guitar Care at Home' })
    await save(page)

    expect(page.sent).toEqual([{ title: 'Guitar Care at Home' }])
    expect(page.wrapper.get('h2').text()).toBe('Guitar Care at Home')
    expect(page.messages()).toEqual(['success: The entry is changed.'])
  })

  it('shows what the files say below each corrected field', async () => {
    const page = await opened(answerWith(mended))
    await press(page, 'Change')

    const said = form(page)
      .findAll('[data-read]')
      .map((line) => line.text().replace(/\s+/g, ' '))
    expect(said).toEqual([
      'The files say: Book Use this',
      'The files say: gc_home Use this',
      'The files say nothing. Use this',
    ])
    const names = useThis(page).map(
      (button) => document.getElementById(button.attributes('aria-describedby')!)!.textContent,
    )
    expect(names).toEqual([
      'The files say: Book',
      'The files say: gc_home',
      'The files say nothing.',
    ])
  })

  it('goes back to what the files say, once it is saved', async () => {
    const page = await opened(answerWith(mended))
    await press(page, 'Change')
    await useThis(page)[1]!.trigger('click')
    await flushPromises()

    expect(field(page, 'title').element.value).toBe('gc_home')
    expect(document.activeElement).toBe(field(page, 'title').element)
    expect(useThis(page)).toHaveLength(2)
    expect(page.sent).toEqual([])

    await field(page, 'person').setValue('Joe Sample')
    await save(page)

    expect(page.sent).toEqual([{ title: null, person: 'Joe Sample' }])
  })

  it.each([
    ['one file', [pdf], ['Book', 'Course', 'Tab', 'Track', 'Video', 'Document']],
    ['several files', [pdf, file('1.mp3')], ['Book', 'Course']],
  ])('offers the kinds that an entry with %s can have', async (_, files, kinds) => {
    const page = await opened(answerWith({ ...plain, folders: [folder('', files)] }))
    await press(page, 'Change')

    const offered = field(page, 'kind').findAll('option')
    expect(offered.map((option) => option.text())).toEqual(kinds)
    await field(page, 'kind').setValue('course')
    await save(page)
    expect(page.sent).toEqual([{ kind: 'course' }])
  })

  it('sends nothing when nothing was changed', async () => {
    const page = await opened(answerWith(plain))
    await press(page, 'Change')
    await save(page)

    expect(page.sent).toEqual([])
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
  })

  it('says why the server refuses it', async () => {
    const page = await opened(answerWith(plain))
    page.server.change = () => problem(409, 'entry_not_changeable', 'It has several files.')
    await press(page, 'Change')
    await field(page, 'kind').setValue('course')
    await save(page)

    expect(form(page).get('[role="alert"]').text()).toBe('It has several files.')
  })
})

// The cover comes from the files of the book, and only the browser finds out whether there is one (003/FR-014).
describe('the cover of a book', () => {
  const cover = (page: Page) => page.wrapper.find('[data-cover]')
  const readable: Entry = { ...book, folders: [folder('Books/Care', [pdf])] }

  it('is shown when it has loaded, in room that it has from the start', async () => {
    const page = await opened(answerWith(readable))
    const image = cover(page).get('img')

    expect(image.attributes('src')).toBe(`/api/v1/library/entries/${id}/cover`)
    expect(image.attributes('alt')).toBe('')
    expect(image.classes()).toContain('invisible')
    const room = cover(page).attributes('class')

    await image.trigger('load')
    expect(image.classes()).not.toContain('invisible')
    expect(cover(page).attributes('class')).toBe(room)
    expectNewLook(page.wrapper)
  })

  it('shows no broken image when there is none', async () => {
    const page = await opened(answerWith(readable))
    await cover(page).get('img').trigger('error')

    expect(cover(page).get('img').classes()).toContain('invisible')
  })

  it.each([
    ['a course', { ...readable, kind: 'course' as const }],
    ['a book without a file', byHand],
    [
      'a book whose files are missing',
      {
        ...book,
        folders: [
          folder('Books/Care', [lost('a.pdf', '2026-12-01T10:00:00Z', { reads_book: true })]),
        ],
      },
    ],
    [
      'a book with nothing but tracks',
      { ...book, paper: true, folders: [folder('Books/Care', [file('1.mp3')])] },
    ],
  ])('is not asked for with %s', async (_, entry) => {
    const page = await opened(answerWith(entry))

    expect(cover(page).exists()).toBe(false)
  })

  it('is hidden again until that of the next book has loaded', async () => {
    const page = await opened(answerWith(readable))
    await cover(page).get('img').trigger('load')
    page.server.other = answerWith({ ...readable, id: otherId })
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()

    expect(cover(page).get('img').attributes('src')).toContain(otherId)
    expect(cover(page).get('img').classes()).toContain('invisible')
  })
})

// A folder of an entry can be separated from it again, or be something else (003/FR-016).
describe('sorting the folders of an entry', () => {
  const place = (path: string, more: Partial<Place> = {}): Place => ({
    path,
    file_kind: null,
    makes_entry: false,
    decision: null,
    ...more,
  })
  const at = (place: Place, library = 'Guitar'): Folder => ({
    ...folder(place.path, [file(`${place.path}.mp3`)], library),
    places: [place],
  })
  const own = place('Books/Care', { makes_entry: true })
  const disc = place('Old/Disc 1', { decision: { path: 'Old', automatic: false } })
  const joined: Entry = { ...book, folders: [at(own), at(disc)] }
  const rows = (page: Page) => page.section('Where it comes from')!.findAll('li')
  const press = async (page: Page, index: number, name: string) => {
    const button = rows(page)
      [index]!.findAll('button')
      .find((found) => found.text() === name)!
    ;(button.element as HTMLElement).focus()
    await button.trigger('click')
    await flushPromises()
  }
  const choices = (page: Page) =>
    page.wrapper
      .findAll<HTMLInputElement>('dialog[open] input[type="radio"]')
      .map(({ element }) => element.value)
  const decide = async (page: Page, choice: string) => {
    await page.wrapper.get(`dialog[open] input[value="${choice}"]`).setValue()
    await page.wrapper.get('dialog[open] form').trigger('submit')
    await flushPromises()
  }
  const gone = () => problem(404, 'not_found')

  it('tells which are there by a decision, and offers to take only that back', async () => {
    const page = await opened(answerWith(joined))

    expect(rows(page).map((row) => row.findAll('button').map((one) => one.text()))).toEqual([
      ['Sort differently'],
      ['Separate', 'Sort differently'],
    ])
    expect(rows(page)[0]!.text()).toContain('Books/Care')
    expect(rows(page)[0]!.text()).not.toContain('by hand')
    expect(rows(page)[1]!.text()).toContain('Sorted by hand with the folder Old')
    expect(page.section('Where it comes from')!.text()).toContain(
      'the files on the server are never moved or changed',
    )
    expect(rows(page)[1]!.text()).not.toContain('Library')
    expectNewLook(page.wrapper)
  })

  it('tells what was joined by itself, and offers to separate it', async () => {
    const byItself = place('Old/Disc 1', { decision: { path: 'Old', automatic: true } })
    const whole = place('Old', { decision: { path: 'Old', automatic: true } })
    const page = await opened(answerWith({ ...book, folders: [at(whole), at(byItself)] }))

    expect(rows(page)[0]!.text()).toContain('Joined by itself, as title and author are equal')
    expect(rows(page)[1]!.text()).toContain(
      'Joined by itself with the folder Old, as title and author are equal',
    )
    expect(rows(page)[0]!.text()).not.toContain('by hand')
    await press(page, 0, 'Separate')
    expect(page.sent).toEqual([{ library_id: otherId, path: 'Old' }])
  })

  it('names the library when there are several', async () => {
    const page = await opened(answerWith({ ...book, folders: [at(own), at(disc, 'Discs')] }))

    expect(rows(page)[1]!.text()).toContain('Library Discs')
  })

  it.each([
    ['by its user', false, false, true],
    ['when it is shared, not by who is no administrator', true, false, false],
    ['when it is shared, by an administrator', true, true, true],
  ])('is done %s', async (_, shared, isAdmin, offered) => {
    const page = await opened(answerWith({ ...joined, shared }), { isAdmin })

    expect(page.section('Where it comes from') !== undefined).toBe(offered)
  })

  it('separates a folder by the decision that put it there', async () => {
    const page = await opened(answerWith(joined))
    page.server.answer = answerWith({ ...joined, folders: [at(own)] })
    await press(page, 1, 'Separate')

    expect(page.sent).toEqual([{ library_id: otherId, path: 'Old' }])
    expect(rows(page)).toHaveLength(1)
    expect(page.unsorted.total.value).toBe(7)
    expect(page.messages()).toEqual(['success: The decision about Old is taken back.'])
    expect(document.activeElement!.textContent!.trim()).toBe('Where it comes from')
  })

  it('leads to the Library when the entry went with the decision', async () => {
    const made = place('Old', { makes_entry: true, decision: { path: 'Old', automatic: false } })
    const page = await opened(answerWith({ ...book, folders: [at(made)] }))
    page.server.answer = gone
    await press(page, 0, 'Separate')

    expect(page.sent).toHaveLength(1)
    expect(page.router.currentRoute.value.fullPath).toBe('/library')
    expect(page.messages()).toEqual([
      'success: The decision about Old is taken back.',
      'info: Guitar Care at Home is no longer in the Library.',
    ])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('asks before corrections are lost with it', async () => {
    const page = await opened(answerWith(joined))
    const question = () => page.wrapper.find('dialog[open][role="alertdialog"]')
    page.server.decide = () => problem(409, 'corrections_lost')
    await press(page, 1, 'Separate')
    expect(question().text()).toContain('what was corrected in it')
    await question().get('[data-action="cancel"]').trigger('click')
    await flushPromises()

    expect(page.sent).toEqual([{ library_id: otherId, path: 'Old' }])
    expect(rows(page)).toHaveLength(2)
    expect(document.activeElement).toBe(rows(page)[1]!.get('button').element)

    await press(page, 1, 'Separate')
    page.server.decide = () => new Response(null, { status: 204 })
    page.server.answer = answerWith({ ...joined, folders: [at(own)] })
    await confirm(page)

    expect(page.sent.at(-1)).toEqual({ library_id: otherId, path: 'Old', lose_corrections: 'true' })
    expect(rows(page)).toHaveLength(1)
    expect(document.activeElement!.textContent!.trim()).toBe('Where it comes from')
  })

  it('stays as it is when that is refused, and the page says why', async () => {
    const page = await opened(answerWith(joined))
    page.server.decide = () => problem(500, 'internal_error')
    await press(page, 1, 'Separate')

    expect(page.section('Where it comes from')!.get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(rows(page)).toHaveLength(2)
  })

  it('does not offer to make of its own folder what the entry is', async () => {
    const page = await opened(answerWith(joined))

    await press(page, 0, 'Sort differently')
    expect(choices(page)).toEqual(['songs', 'song', 'course', 'entry', 'single', 'left_out'])
    await page.wrapper.get('dialog[open] button[aria-label="Close"]').trigger('click')
    await press(page, 1, 'Sort differently')
    expect(choices(page)).toEqual([
      'songs',
      'song',
      'book',
      'course',
      'entry',
      'single',
      'left_out',
    ])
  })

  it('sorts a folder differently and stays while the entry is there', async () => {
    const page = await opened(answerWith(joined))
    page.server.decide = () =>
      Response.json({
        library_id: otherId,
        library: 'Guitar',
        path: 'Old/Disc 1',
        choice: 'left_out',
        entry: null,
      })
    page.server.answer = answerWith({ ...joined, folders: [at(own)] })
    await press(page, 1, 'Sort differently')
    await decide(page, 'left_out')

    expect(page.sent).toEqual([{ library_id: otherId, path: 'Old/Disc 1', choice: 'left_out' }])
    expect(rows(page)).toHaveLength(1)
    expect(page.unsorted.total.value).toBe(7)
    expect(page.messages()).toEqual(['success: Disc 1 is left out.'])
  })

  it('does not take the user away from where they went meanwhile', async () => {
    const page = await opened(answerWith(joined))
    let late: (response: Response) => void = () => {}
    page.server.decide = () => new Promise((resolve) => (late = resolve))
    await press(page, 1, 'Separate')
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()
    page.server.other = gone
    late(new Response(null, { status: 204 }))
    await flushPromises()

    expect(page.router.currentRoute.value.params.id).toBe(otherId)
    expect(page.wrapper.get('h2').text()).toBe('Another Book')
  })
})

const tab: Entry = { ...book, kind: 'tab', title: 'Long Road', person: 'The Placeholders' }

describe('the songs of an entry', () => {
  const songs = (page: Page) => page.section('Songs')!

  it('are listed with their artists, each a link to its page', async () => {
    const page = await opened(answerWith({ ...tab, songs: [longRoad, blueDoor] }))

    expect(
      songs(page)
        .findAll('li')
        .map((row) => row.text()),
    ).toEqual([
      expect.stringMatching(/^Long Road\s*The Placeholders$/),
      expect.stringMatching(/^Blue Door\s*No artist$/),
    ])
    expect(
      songs(page)
        .findAll('a')
        .map((link) => link.attributes('href')),
    ).toEqual(['/songs/road', '/songs/door'])
    // It has one, so only another one can get it, too.
    expect(
      songs(page)
        .findAll('button')
        .map((button) => button.text()),
    ).toEqual(['Add to a song'])
    expectNewLook(page.wrapper)
  })

  it.each([
    ['tab', true],
    ['track', true],
    ['video', true],
    ['document', true],
    ['book', false],
    ['course', false],
  ] as const)('are none yet of a %s, which can become one: %s', async (kind, can) => {
    const page = await opened(answerWith({ ...tab, kind, shared: true }))

    expect(songs(page).text()).toContain('It is in none of your songs yet.')
    expect(page.button('Make it a song') !== undefined).toBe(can)
    expect(page.button('Add to a song')).toBeDefined()
  })
})

describe('an entry that becomes a song', () => {
  const alert = (page: Page) => page.section('Songs')!.find('[role="alert"]')

  // Only the person of a tab or a track is an artist.
  it.each([
    ['tab', 'The Placeholders'],
    ['track', 'The Placeholders'],
    ['video', ''],
    ['document', ''],
  ] as const)('of a %s has its title, and the artist “%s”', async (kind, artist) => {
    const page = await opened(answerWith({ ...tab, kind }))
    await press(page, 'Make it a song')

    expect(page.sent).toEqual([
      { title: 'Long Road', artist },
      { song: 'road', entry: id, body: {} },
    ])
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/road')
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
    expect(page.messages()).toEqual(['success: The song is added.'])
  })

  it('is added to the song that has its title and artist', async () => {
    const page = await opened(answerWith(tab))
    page.server.make = () => Response.json(songOf(longRoad))
    await press(page, 'Make it a song')

    expect(page.sent).toHaveLength(2)
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/road')
    expect(page.messages()).toEqual([
      'success: Long Road is added to the song that you have already.',
    ])
  })

  it('leads to the song that it has by now', async () => {
    const page = await opened(answerWith(tab))
    page.server.answer = answerWith({ ...tab, songs: [longRoad] })
    await press(page, 'Make it a song')

    expect(page.sent).toEqual([])
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/road')
    expect(page.messages()).toEqual(['info: Long Road has a song already.'])
  })

  it('says beside the button what did not work, and goes on from there', async () => {
    const page = await opened(answerWith(tab))
    page.server.make = () =>
      problemWithFields([{ field: 'title', message: 'Use fewer characters.' }], 422, 'invalid_song')
    await press(page, 'Make it a song')
    expect(alert(page).text()).toBe('Use fewer characters.')

    page.server.make = () => Response.json(songOf(longRoad), { status: 201 })
    page.server.attach = () => problem(500, 'internal_error')
    await press(page, 'Make it a song')
    expect(alert(page).text()).toBe(
      'The song is there, but Long Road was not added to it. Something went wrong on the server. Try again.',
    )
    expect(document.activeElement).toBe(page.button('Make it a song')!.element)

    page.server.make = () => Response.json(songOf(longRoad))
    page.server.attach = () => Response.json(songOf(longRoad))
    await press(page, 'Make it a song')
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/road')
  })

  it('does not say so any more once it was added to a song', async () => {
    const page = await opened(answerWith(tab))
    page.server.make = () => problem(500, 'internal_error')
    await press(page, 'Make it a song')
    expect(alert(page).exists()).toBe(true)

    await press(page, 'Add to a song')
    page.server.answer = answerWith({ ...tab, songs: [blueDoor] })
    await page.wrapper.get('[aria-label="Add to Blue Door"]').trigger('click')
    await flushPromises()

    expect(page.section('Songs')!.text()).toContain('Blue Door')
    expect(alert(page).exists()).toBe(false)
  })

  it('that is no more loads the page again', async () => {
    const page = await opened(answerWith(tab))
    page.server.answer = () => problem(404, 'not_found', 'No entry has this ID.')
    await press(page, 'Make it a song')

    expect(page.messages()).toEqual(['error: No entry has this ID.'])
    expect(page.wrapper.get('h2').text()).toBe('Entry not found')
    expect(document.activeElement).toBe(page.wrapper.get('a').element)
  })

  it('leaves the user where they went meanwhile', async () => {
    const page = await opened(answerWith(tab))
    let release = () => {}
    page.server.attach = () =>
      new Promise((resolve) => (release = () => resolve(Response.json(songOf(longRoad)))))
    await press(page, 'Make it a song')
    expect(page.button('Make it a song')!.attributes('aria-disabled')).toBe('true')
    expect(page.button('Add to a song')!.attributes('aria-disabled')).toBe('true')

    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()
    expect(page.button('Add to a song')!.attributes('aria-disabled')).toBeUndefined()
    release()
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Another Book')
    expect(page.messages()).toEqual(['success: The song is added.'])
  })

  it('says what did not work after the user went elsewhere', async () => {
    const page = await opened(answerWith(tab))
    let release = () => {}
    page.server.attach = () =>
      new Promise((resolve) => (release = () => resolve(problem(500, 'internal_error'))))
    await press(page, 'Make it a song')
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()
    release()
    await flushPromises()

    expect(page.messages()).toEqual([
      'error: The song is there, but Long Road was not added to it. Something went wrong on the server. Try again.',
    ])
  })

  it('leads nowhere when the user left for another page', async () => {
    const page = await opened(answerWith(tab))
    let release = () => {}
    page.server.attach = () =>
      new Promise((resolve) => (release = () => resolve(Response.json(songOf(longRoad)))))
    await press(page, 'Make it a song')
    await page.router.push('/library')
    release()
    await flushPromises()

    expect(page.router.currentRoute.value.fullPath).toBe('/library')
  })

  it('leads to the sign-in page when the session ended', async () => {
    const page = await opened(answerWith(tab))
    page.server.signedIn = false
    page.server.make = () => problem(401, 'unauthenticated')
    await press(page, 'Make it a song')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('an entry that is added to a song', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const dialog = (page: Page) => page.wrapper.get('dialog[open]')
  const isOpen = (page: Page) => page.wrapper.find('dialog[open]').exists()
  const rows = (page: Page) => dialog(page).findAll('[data-songs] li')
  const status = (page: Page) => dialog(page).get('[role="status"]').text()
  const field = (page: Page, name: string) => dialog(page).get<HTMLInputElement>(`[name="${name}"]`)
  const choosing = async (more: Partial<Entry> = {}) => {
    const page = await opened(answerWith({ ...book, ...more }))
    await press(page, 'Add to a song')

    return page
  }
  const choose = async (page: Page, name: string) => {
    await dialog(page).get(`button[aria-label="Add to ${name}"]`).trigger('click')
    await flushPromises()
  }
  // held keeps the answer to what a song gets until the function that it returns is called.
  const held = (page: Page) => {
    let release = () => {}
    page.server.attach = () =>
      new Promise((resolve) => (release = () => resolve(Response.json(songOf(longRoad)))))

    return async () => {
      release()
      await flushPromises()
    }
  }

  it('is offered all songs, then those that match, and is told which have it', async () => {
    const page = await choosing({ songs: [blueDoor] })
    expect(dialog(page).get('h2').text()).toBe('Add to a song')
    expect(page.server.searched).toEqual([null])
    expect(document.activeElement).toBe(dialog(page).get('input[type="search"]').element)
    expect(rows(page)[0]!.text()).toMatch(/^Long Road\s*The Placeholders\s*Add$/)
    expect(rows(page)[1]!.text()).toMatch(/^Blue Door\s*No artist\s*Has it already$/)
    expect(status(page)).toBe('2 songs')
    expectNewLook(page.wrapper)

    page.server.songs = []
    await dialog(page).get('input[type="search"]').setValue('zither')
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(page.server.searched).toEqual([null, 'zither'])
    expect(status(page)).toBe('No song found for “zither”.')
  })

  it('says when there is no song, and when there are more', async () => {
    const page = await opened(answerWith(book))
    page.server.songs = []
    await press(page, 'Add to a song')
    expect(status(page)).toBe('You have no songs yet.')

    await dialog(page).get('[aria-label="Close"]').trigger('click')
    page.server.songs = [{ ...longRoad, has: [] }]
    page.server.moreSongs = 'more'
    await press(page, 'Add to a song')
    expect(status(page)).toBe(
      'Only the first songs are listed. Search for the title to find another.',
    )
  })

  it('is on the page of the entry with its song, to which nothing leads away', async () => {
    const page = await choosing()
    await field(page, 'note').setValue('page 42')
    page.server.answer = answerWith({ ...book, songs: [longRoad] })
    await choose(page, 'Long Road, The Placeholders')

    expect(page.sent).toEqual([{ song: 'road', entry: id, body: { note: 'page 42' } }])
    expect(isOpen(page)).toBe(false)
    expect(page.messages()).toEqual(['success: Guitar Care at Home is added to Long Road.'])
    expect(page.section('Songs')!.get('li').text()).toContain('Long Road')
    expect(page.router.currentRoute.value.fullPath).toBe(`/library/entries/${id}`)
    expect(document.activeElement).toBe(page.button('Add to a song')!.element)
  })

  it('is refused beside the song, or at the note', async () => {
    const page = await choosing()
    page.server.attach = () => problem(409, 'too_many', 'This song has the most entries allowed.')
    await choose(page, 'Blue Door')
    expect(rows(page)[1]!.get('[role="alert"]').text()).toBe(
      'This song has the most entries allowed.',
    )
    expect(rows(page)[0]!.find('[role="alert"]').exists()).toBe(false)

    page.server.attach = () =>
      problemWithFields([{ field: 'note', message: 'The note is too long.' }], 422, 'invalid_song')
    await choose(page, 'Blue Door')
    expect(dialog(page).find('[role="alert"]').exists()).toBe(false)
    expect(dialog(page).text()).toContain('The note is too long.')
    expect(document.activeElement).toBe(field(page, 'note').element)
  })

  it('loads the page again when the song is no more', async () => {
    const page = await choosing()
    page.server.attach = () => problem(404, 'not_found', 'No song has this ID.')
    page.server.answer = answerWith({ ...book, title: 'Loaded Again' })
    await choose(page, 'Long Road, The Placeholders')

    expect(isOpen(page)).toBe(false)
    expect(page.messages()).toEqual(['error: No song has this ID.'])
    expect(page.wrapper.get('h2').text()).toBe('Loaded Again')
  })

  it('goes to a new song, too', async () => {
    const page = await choosing()
    await dialog(page).get('input[type="search"]').setValue('Long Road')
    await field(page, 'note').setValue('page 42')
    await press(page, 'New song')
    const form = page.wrapper.findAll('dialog[open]').at(-1)!
    expect(form.get<HTMLInputElement>('[name="title"]').element.value).toBe('Long Road')
    await form.get('[name="artist"]').setValue('The Placeholders')
    page.server.answer = answerWith({ ...book, songs: [longRoad] })
    await form.get('form').trigger('submit')
    await flushPromises()

    expect(page.sent).toEqual([
      { title: 'Long Road', artist: 'The Placeholders' },
      { song: 'road', entry: id, body: { note: 'page 42' } },
    ])
    expect(isOpen(page)).toBe(false)
    expect(page.messages()).toEqual(['success: Guitar Care at Home is added to Long Road.'])
    expect(page.router.currentRoute.value.fullPath).toBe(`/library/entries/${id}`)
    expect(page.section('Songs')!.get('li').text()).toContain('Long Road')
  })

  it('says beside “New song” that the new song did not get it', async () => {
    const page = await choosing()
    page.server.attach = () => problem(500, 'internal_error')
    await press(page, 'New song')
    await page.wrapper.findAll('dialog[open]').at(-1)!.get('form').trigger('submit')
    await flushPromises()

    expect(page.wrapper.findAll('dialog[open]')).toHaveLength(1)
    expect(dialog(page).get('[role="alert"]').text()).toBe(
      'Long Road is there, but this was not added to it. Something went wrong on the server. Try again.',
    )
    expect(document.activeElement).toBe(page.button('New song')!.element)
  })

  it('leaves another entry alone, to which the user went meanwhile', async () => {
    const page = await choosing()
    const release = held(page)
    await choose(page, 'Long Road, The Placeholders')
    expect(rows(page)[1]!.get('button').attributes('aria-disabled')).toBe('true')
    expect(page.button('New song')!.attributes('aria-disabled')).toBe('true')
    await page.router.push(`/library/entries/${otherId}`)
    await flushPromises()
    await press(page, 'Add to a song')
    await release()

    expect(isOpen(page)).toBe(true)
    expect(page.wrapper.get('h2').text()).toBe('Another Book')
    expect(page.messages()).toEqual(['success: Guitar Care at Home is added to Long Road.'])
  })
})
