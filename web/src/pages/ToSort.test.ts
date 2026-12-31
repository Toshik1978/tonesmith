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
import { meResponse, problem, stubApi } from '../testing/apiStub'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { expectNewLook } from '../testing/newLook'

// Sorting by hand what the layout has no place for, and taking it back (003/US4, 003/FR-015
// and 003/FR-016).

type Item = components['schemas']['LibraryUnsortedItem']
type Placement = components['schemas']['LibraryPlacement']
type Result = components['schemas']['LibraryResult']
type Preview = components['schemas']['LibrarySongPreview']

const library = '00000000-0000-4000-8000-00000000000a'
const bookId = '00000000-0000-4000-8000-000000000001'

const nothing = { tab: 0, track: 0, video: 0, document: 0, ebook: 0, other: 0 }

const discs: Item = {
  library_id: library,
  library: 'Guitar',
  shared: false,
  path: 'Discs of 2009',
  is_folder: true,
  files: { ...nothing, track: 12, document: 1 },
  names: ['01 Intro.mp3', '02 Etude.mp3', '03 Waltz.mp3'],
}
const riff: Item = {
  ...discs,
  path: 'Books/riff.gp',
  is_folder: false,
  files: { ...nothing, tab: 1 },
  names: ['riff.gp'],
}

const placed = (path: string, more: Partial<Placement> = {}): Placement => ({
  library_id: library,
  library: 'Guitar',
  shared: false,
  path,
  is_folder: true,
  choice: 'left_out',
  entry: null,
  automatic: false,
  ...more,
})
const joined = placed('Old/Disc', {
  choice: 'entry',
  entry: { id: bookId, kind: 'book', title: 'Kitchen Table Chords' },
})

const found = (title: string, more: Partial<Result> = {}): Result => ({
  entry_id: `id of ${title}`,
  kind: 'book',
  title,
  person: '',
  guessed: false,
  shared: false,
  missing: false,
  reason: null,
  file: null,
  single_file: null,
  ...more,
})

const noSongs: Preview = {
  songs: 0,
  artists: 0,
  without_artist: 0,
  examples: [],
  artist_as_title: '',
}

// unlessWanted is the answer of a server on which a decision would delete an entry with corrections: a refusal, unless
// the request says that this is wanted.
const lost = 'It would be deleted with what was corrected in it.'
const unlessWanted = (request: object, answer: () => Response) =>
  'lose_corrections' in request ? answer() : problem(409, 'corrections_lost', lost)

// opened opens the page. The server gives two items, or two decisions, at a time.
async function opened({
  items = [] as Item[],
  decisions = [] as Placement[],
  libraries = 1,
  isAdmin = false,
  address = '/library/to-sort',
} = {}) {
  const server = {
    items,
    decisions,
    libraries,
    fails: '' as '' | 'unsorted' | 'placements',
    signedIn: true,
    // held keeps back the answers about what waits, as they were when they were asked for.
    held: null as Promise<void> | null,
    results: [] as Result[],
    preview: (() => Response.json(noSongs)) as (
      query: Record<string, string>,
    ) => Response | Promise<Response>,
    put: ({ path, choice }: Record<string, string>): Response | Promise<Response> => {
      server.items = server.items.filter((item) => item.path !== path)
      const made = placed(path!, {
        choice: choice as Placement['choice'],
        entry:
          choice === 'book' || choice === 'course' || choice === 'entry'
            ? { id: bookId, kind: choice === 'course' ? 'course' : 'book', title: 'A Title' }
            : null,
      })
      server.decisions = [...server.decisions, made]

      return Response.json(made)
    },
    undo: ({ path }: Record<string, string>): Response | Promise<Response> => {
      server.decisions = server.decisions.filter((one) => one.path !== path)
      server.items = [...server.items, { ...discs, path: path! }]

      return new Response(null, { status: 204 })
    },
  }
  const sent: Record<string, string>[] = []
  const searched: Record<string, string>[] = []
  const previewed: Record<string, string>[] = []
  const queryOf = (request: Request) => Object.fromEntries(new URL(request.url).searchParams)
  const pageOf = (all: unknown[], request: Request) => {
    const from = Number(queryOf(request).cursor ?? 0)

    return {
      some: all.slice(from, from + 2),
      next_cursor: from + 2 < all.length ? String(from + 2) : null,
    }
  }
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      server.signedIn ? meResponse({ is_admin: isAdmin }) : problem(401, 'unauthenticated'),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/library/unsorted': async (request) => {
      if (!server.signedIn) {
        return problem(401, 'unauthenticated')
      }
      const { some, next_cursor } = pageOf(server.items, request)

      const answer =
        server.fails === 'unsorted'
          ? problem(500, 'internal_error')
          : Response.json({
              items: some,
              next_cursor,
              total: server.items.length,
              libraries: server.libraries,
            })
      await server.held

      return answer
    },
    'GET /api/v1/library/placements': (request) => {
      const { some, next_cursor } = pageOf(server.decisions, request)

      return server.fails === 'placements'
        ? problem(500, 'internal_error')
        : Response.json({ placements: some, next_cursor })
    },
    'PUT /api/v1/library/placements': async (request) => {
      const body = (await request.clone().json()) as Record<string, string>
      sent.push(body)

      return server.put(body)
    },
    'DELETE /api/v1/library/placements': (request) => {
      sent.push(queryOf(request))

      return server.undo(queryOf(request))
    },
    'GET /api/v1/library/song-preview': (request) => {
      previewed.push(queryOf(request))

      return server.preview(queryOf(request))
    },
    'GET /api/v1/library/entries': (request) => {
      const query = queryOf(request)
      searched.push(query)

      return Response.json({
        // With shared the server leaves out what is no entry.
        results: server.results.filter(
          ({ kind, shared, entry_id }) =>
            kind === query.kind &&
            (!query.shared || (entry_id !== null && String(shared) === query.shared)),
        ),
        next_cursor: null,
        has_libraries: true,
        unreachable_libraries: [],
      })
    },
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  const toasts = createToasts()
  const unsorted = createUnsorted()
  await router.push(address)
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

  const plain = (text: string) => text.replace(/\s+/g, ' ').trim()
  // rowsOf are the texts of each row of a list, apart.
  const rowsOf = (list: string) =>
    wrapper.findAll(`${list} > li`).map((row) =>
      row
        .findAll('[data-path], p, button')
        .map((part) => plain(part.text()))
        .join(' | '),
    )

  return {
    wrapper,
    router,
    server,
    sent,
    searched,
    previewed,
    unsorted,
    toasts: () => toasts.items.value,
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    text: () => plain(wrapper.text()),
    status: () => wrapper.get('[data-waiting]').text(),
    items: () => rowsOf('[data-items]'),
    decided: () => rowsOf('[data-decisions]'),
    dialog: () => wrapper.find('dialog[open]:not([role])'),
    question: () => wrapper.find('dialog[open][role="alertdialog"]'),
    button: (name: string, index = 0) =>
      wrapper.findAll('button').filter((one) => one.text() === name)[index],
  }
}

type Page = Awaited<ReturnType<typeof opened>>

async function press(page: Page, name: string, index = 0) {
  const button = page.button(name, index)!
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()
}
const choices = (page: Page) =>
  page
    .dialog()
    .findAll<HTMLInputElement>('input[type="radio"]')
    .map(({ element }) => element.value)
async function choose(page: Page, choice: string) {
  await page.dialog().get(`input[value="${choice}"]`).setValue()
  await flushPromises()
}
// answer answers the question before something is lost.
async function answer(page: Page, action: 'confirm' | 'cancel') {
  await page.question().get(`[data-action="${action}"]`).trigger('click')
  await flushPromises()
}
async function save(page: Page) {
  await page.dialog().get('form').trigger('submit')
  await flushPromises()
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})
enableAutoUnmount(afterEach)
afterEach(() => {
  vi.useRealTimers()
  document.body.innerHTML = ''
})

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

describe('what waits to be sorted', () => {
  it('is one item for a folder, with what lies in it, and one for a file', async () => {
    const page = await opened({ items: [discs, riff] })

    expect(page.wrapper.get('h2').text()).toBe('To sort')
    expect(page.status()).toBe('2 items wait to be sorted.')
    expect(page.items()).toEqual([
      'Discs of 2009 | 12 tracks, 1 document | Such as 01 Intro.mp3, 02 Etude.mp3, 03 Waltz.mp3 | Sort',
      'Books/riff.gp | 1 tab | Sort',
    ])
    const [way, name] = page.wrapper.findAll('[data-items] > li')[1]!.findAll('[data-path] span')
    expect(way!.text()).toBe('Books/')
    expect(way!.classes()).toContain('text-muted-foreground')
    expect(name!.classes()).toContain('font-semibold')
    const sort = page.button('Sort')!
    const described = sort.attributes('aria-describedby')!
    expect(document.getElementById(described)!.textContent).toBe('Discs of 2009')
    // 003/FR-016: in plain words.
    expect(page.text()).toContain('the files on the server are never moved or changed')
    expectNewLook(page.wrapper)
  })

  it('can be opened when it is a folder, and so can what was decided', async () => {
    const page = await opened({
      items: [discs, riff],
      decisions: [placed('Old & new/Disc #1'), placed('Tabs/riff.gp', { is_folder: false })],
    })
    const links = (list: string) =>
      page.wrapper
        .findAll(`${list} > li`)
        .map((row) =>
          row.findAll('a').map((link) => [link.text(), pathIn(link.attributes('href')!)]),
        )
    const pathIn = (address: string) => {
      const { pathname, searchParams } = new URL(address, 'http://x')

      return [pathname, searchParams.get('library'), searchParams.get('path')]
    }

    expect(links('[data-items]')).toEqual([
      [['Open', ['/library/folder', library, 'Discs of 2009']]],
      [],
    ])
    expect(links('[data-decisions]')).toEqual([
      [['Open', ['/library/folder', library, 'Old & new/Disc #1']]],
      [],
    ])
    for (const [list, name] of [
      ['[data-items]', 'Discs of 2009'],
      ['[data-decisions]', 'Old & new/Disc #1'],
    ] as const) {
      const described = page.wrapper.get(`${list} a`).attributes('aria-describedby')!
      expect(document.getElementById(described)!.textContent).toBe(name)
    }
  })

  it('names all files of a folder that has only a few', async () => {
    const page = await opened({
      items: [{ ...discs, files: { ...nothing, track: 2, other: 1 } }],
    })

    expect(page.items()[0]).toContain(
      '2 tracks, 1 other file | 01 Intro.mp3, 02 Etude.mp3, 03 Waltz.mp3',
    )
    expect(page.status()).toBe('1 item waits to be sorted.')
  })

  it('names the library when the user has several', async () => {
    const page = await opened({ items: [discs], decisions: [joined], libraries: 2 })

    expect(page.items()[0]).toContain('Library Guitar')
    expect(page.decided()[0]).toContain('Library Guitar')
    const one = await opened({ items: [discs], decisions: [joined] })
    expect(one.text()).not.toContain('Library Guitar')
  })

  it('is marked where everyone sees it, and so is what was decided there', async () => {
    const page = await opened({
      items: [discs, { ...riff, shared: true }],
      decisions: [joined, { ...placed('Backup'), shared: true }],
    })
    const marked = (list: string) =>
      page.wrapper.findAll(`${list} > li`).map((row) => row.find('[data-shared]').exists())

    expect(marked('[data-items]')).toEqual([false, true])
    expect(marked('[data-decisions]')).toEqual([false, true])
    expect(page.wrapper.get('[data-shared]').text()).toBe('Shared')
  })

  it.each([true, false])('says in the dialog who sees it when it is shared: %s', async (shared) => {
    const page = await opened({ items: [{ ...discs, shared }], isAdmin: true })
    await press(page, 'Sort')

    expect(page.dialog().text().split('Everyone sees this change.')).toHaveLength(shared ? 2 : 1)
  })

  it('comes with "Show more", which gives the focus to the first new item', async () => {
    const page = await opened({ items: [discs, riff, { ...discs, path: 'Third' }] })
    expect(page.status()).toBe('3 items wait to be sorted. The first 2 are listed.')

    await press(page, 'Show more')

    expect(page.items()).toHaveLength(3)
    expect(document.activeElement?.textContent).toContain('Third')
    expect(page.button('Show more')).toBeUndefined()
  })

  it('tells the navigation how much it is', async () => {
    const page = await opened({ items: [discs, riff, { ...discs, path: 'Third' }] })

    expect(page.unsorted.total.value).toBe(3)
  })

  it('does not take an old number from further items that come after a decision', async () => {
    const third = { ...discs, path: 'Third' }
    const page = await opened({ items: [discs, riff, third], decisions: [joined] })
    let release = () => {}
    page.server.held = new Promise((resolve) => (release = resolve))
    await press(page, 'Show more')
    page.server.held = null
    await press(page, 'Undo')
    expect(page.unsorted.total.value).toBe(4)

    release()
    await flushPromises()

    expect(page.unsorted.total.value).toBe(4)
    expect(page.status()).toContain('4 items wait')
  })

  it.each([
    ['without a library', 0, 'An administrator connects folders'],
    ['with everything filed', 1, 'waits here'],
  ])('is nothing for a user %s, and the page says what comes here', async (_, libraries, text) => {
    const page = await opened({ libraries })

    expect(page.wrapper.get('h3').text()).toBe('Nothing to sort')
    expect(page.text()).toContain(text)
    expect(page.wrapper.findAll('h3')).toHaveLength(1)
  })

  it('that could not be loaded is asked for again, beside the decisions', async () => {
    const page = await opened({ items: [discs], decisions: [joined] })
    page.server.fails = 'unsorted'
    await page.router.push('/library/entries/x')
    await page.router.push('/library/to-sort')
    await flushPromises()
    expect(page.wrapper.get('[role="alert"]').text()).toBe('What waits could not be loaded.')
    expect(page.decided()).toHaveLength(1)

    page.server.fails = ''
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(page.items()).toHaveLength(1)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened({ items: [discs] })
    page.server.signedIn = false
    await page.router.push('/library/entries/x')
    await page.router.push('/library/to-sort')
    await flushPromises()

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('sorting', () => {
  it('offers what a folder can be in one group, and says that no file is touched', async () => {
    const page = await opened({ items: [discs, riff] })
    await press(page, 'Sort')

    expect(page.dialog().get('h2').text()).toBe('Sort Discs of 2009')
    expect(choices(page)).toEqual([
      'songs',
      'song',
      'book',
      'course',
      'entry',
      'single',
      'left_out',
    ])
    const names = page.dialog().findAll('input[type="radio"]')
    expect(new Set(names.map((radio) => radio.attributes('name'))).size).toBe(1)
    expect(page.dialog().text()).toContain('Nothing is moved, renamed or changed on the server')
    expect(document.activeElement).toBe(names[0]!.element)
    expectNewLook(page.wrapper)
  })

  it('offers for a single file only what it can be', async () => {
    const page = await opened({ items: [discs, riff] })
    await press(page, 'Sort', 1)

    expect(choices(page)).toEqual(['entry', 'single', 'left_out'])
    expect(page.dialog().text()).toContain('Keep the file as a single entry')
  })

  it.each([
    ['book', 'Discs of 2009 is a new book.', true],
    ['course', 'Discs of 2009 is a new course.', true],
    ['songs', 'Discs of 2009 is sorted as songs by artist.', false],
    ['song', 'Discs of 2009 is one song.', false],
    ['single', 'Discs of 2009 is kept as single entries.', false],
    ['left_out', 'Discs of 2009 is left out.', false],
  ])('makes a folder "%s", says so and lists the decision', async (choice, said, hasLink) => {
    const page = await opened({ items: [discs, riff] })
    await press(page, 'Sort')
    await choose(page, choice)
    await save(page)

    expect(page.sent).toEqual([{ library_id: library, path: 'Discs of 2009', choice }])
    expect(page.dialog().exists()).toBe(false)
    expect(page.items()).toHaveLength(1)
    expect(page.status()).toBe('1 item waits to be sorted.')
    expect(page.unsorted.total.value).toBe(1)
    expect(page.decided()).toHaveLength(1)
    expect(page.messages()).toEqual([`success: ${said}`])
    expect(page.toasts()[0]!.link?.to).toEqual(
      hasLink ? { name: 'library-entry', params: { id: bookId } } : undefined,
    )
    // The button that opened the dialog is gone.
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('needs a choice', async () => {
    const page = await opened({ items: [discs] })
    await press(page, 'Sort')
    await save(page)

    expect(page.sent).toEqual([])
    const group = page.dialog().get('fieldset')
    const error = document.getElementById(group.attributes('aria-describedby')!)
    expect(error!.textContent!.trim()).toBe('Choose what it is.')
    expect(document.activeElement).toBe(page.dialog().get('input').element)
  })

  it('says why it was refused, and keeps the choice', async () => {
    const page = await opened({ items: [discs] })
    page.server.put = () => problem(500, 'internal_error')
    await press(page, 'Sort')
    await choose(page, 'book')
    await save(page)

    expect(page.dialog().get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(page.dialog().get<HTMLInputElement>('input[value="book"]').element.checked).toBe(true)
  })

  it('closes when there is nothing left to decide about', async () => {
    const page = await opened({ items: [discs, riff] })
    page.server.put = () => {
      page.server.items = [riff]

      return problem(404, 'not_found', 'There is nothing at this path.')
    }
    await press(page, 'Sort')
    await choose(page, 'book')
    await save(page)

    expect(page.dialog().exists()).toBe(false)
    expect(page.messages()).toEqual(['error: There is nothing at this path.'])
    expect(page.items()).toHaveLength(1)
  })

  it('tells a refusal in a toast when the dialog was closed', async () => {
    const page = await opened({ items: [discs] })
    let late: (response: Response) => void = () => {}
    page.server.put = () => new Promise((resolve) => (late = resolve))
    await press(page, 'Sort')
    await choose(page, 'book')
    await save(page)
    await press(page, 'Cancel')
    late(problem(500, 'internal_error'))
    await flushPromises()

    expect(page.messages()).toEqual([
      'error: Sorting Discs of 2009 failed. Something went wrong on the server. Try again.',
    ])
  })
})

describe('sorting as songs', () => {
  const some: Preview = {
    songs: 81,
    artists: 47,
    without_artist: 2,
    examples: [
      { title: 'Blue Door', artist: 'The Placeholders' },
      { title: 'Old Riff', artist: '' },
    ],
    artist_as_title: '',
  }
  const asked = async (preview?: Page['server']['preview']) => {
    const page = await opened({ items: [discs, riff] })
    if (preview) {
      page.server.preview = preview
    }
    await press(page, 'Sort')

    return page
  }
  const region = (page: Page) => page.dialog().get('[data-preview]')
  const said = (page: Page) => region(page).text().replace(/\s+/g, ' ')

  it('is offered with words for each', async () => {
    const page = await asked()
    const labels = page.dialog().findAll('label').slice(0, 2)

    expect(labels.map((label) => label.findAll('span span').map((one) => one.text()))).toEqual([
      ['Songs by artist', 'Its folders are artists, with their songs in them.'],
      ['One song', 'Everything in it is one song, named after the folder.'],
    ])
  })

  it('says what comes of it, for a screen reader too, and leaves the focus', async () => {
    const page = await asked(() => Response.json(some))
    // It is in the page before it has words, or they are not read out.
    expect(region(page).attributes('role')).toBe('status')
    expect(said(page)).toBe('')
    const radio = page.dialog().get('input[value="songs"]').element as HTMLElement
    radio.focus()
    await choose(page, 'songs')

    expect(page.previewed).toEqual([
      { library_id: library, path: 'Discs of 2009', choice: 'songs' },
    ])
    expect(region(page).get('p').text()).toBe('This makes 81 songs, 2 of them without an artist.')
    expect(said(page)).toContain('Such as')
    expect(
      region(page)
        .findAll('li')
        .map((one) => one.text()),
    ).toEqual(['Blue Door (The Placeholders)', 'Old Riff'])
    expect(document.activeElement).toBe(radio)
    expectNewLook(page.wrapper)
  })

  it('says it between the choices and the buttons, as it belongs to none of the choices', async () => {
    const page = await asked()
    const [group, buttons] = [page.dialog().get('fieldset'), page.dialog().get('[type="submit"]')]
    const follows = (first: Element, second: Element) =>
      Boolean(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING)

    expect(group.find('[data-preview]').exists()).toBe(false)
    expect(follows(group.element, region(page).element)).toBe(true)
    expect(follows(region(page).element, buttons.element)).toBe(true)
  })

  it('says when nothing in it can be a song', async () => {
    const page = await asked()
    await choose(page, 'song')

    expect(said(page)).toBe('Nothing in it can be a song.')
  })

  it('says it anew for another choice, and nothing for one without songs', async () => {
    const page = await asked(({ choice }) =>
      Response.json(choice === 'songs' ? some : { ...noSongs, songs: 1, without_artist: 1 }),
    )
    await choose(page, 'songs')
    await choose(page, 'song')
    expect(said(page)).toBe('This makes 1 song without an artist.')

    await choose(page, 'book')
    expect(said(page)).toBe('')
    expect(page.previewed.map(({ choice }) => choice)).toEqual(['songs', 'song'])
  })

  it.each([
    ['song', 'This makes 1 song by 1 artist.'],
    ['book', ''],
  ])('does not show a late answer when "%s" is chosen by then', async (choice, shown) => {
    let late: (response: Response) => void = () => {}
    const page = await asked((query) =>
      query.choice === 'songs'
        ? new Promise((resolve) => (late = resolve))
        : Response.json({ ...noSongs, songs: 1, artists: 1 }),
    )
    await choose(page, 'songs')
    expect(said(page)).toBe('Counting the songs…')
    await choose(page, choice)
    late(Response.json(some))
    await flushPromises()

    expect(said(page)).toBe(shown)
  })

  it('does not show what it said when the dialog is opened again', async () => {
    const page = await asked(() => Response.json(some))
    await choose(page, 'songs')
    await press(page, 'Cancel')
    await press(page, 'Sort')

    expect(said(page)).toBe('')
  })

  it.each([
    ['on its way', () => new Promise<Response>(() => {}), 'Counting the songs…'],
    [
      'refused',
      () => problem(500, 'internal_error'),
      'The songs could not be counted. You can still save.',
    ],
  ])('is saved while the preview is %s', async (_, preview, shown) => {
    const page = await asked(preview)
    await choose(page, 'songs')
    expect(said(page)).toBe(shown)
    await save(page)

    expect(page.sent).toEqual([{ library_id: library, path: 'Discs of 2009', choice: 'songs' }])
    expect(page.dialog().exists()).toBe(false)
  })

  const question =
    'The tabs say that The Placeholders is an artist, not a song. Are the artists one folder further down?'
  const tooHigh = ({ choice }: Record<string, string>) =>
    Response.json(choice === 'songs' ? { ...some, artist_as_title: 'The Placeholders' } : some)

  it('asks whether the artists are one folder further down, and is saved all the same', async () => {
    const page = await asked(tooHigh)
    await choose(page, 'songs')

    expect(said(page)).toContain(question)
    expect(region(page).get('a').text()).toBe('Open Discs of 2009')
    expectNewLook(page.wrapper)
    await save(page)
    expect(page.sent).toEqual([{ library_id: library, path: 'Discs of 2009', choice: 'songs' }])
    expect(page.dialog().exists()).toBe(false)
  })

  it('leads to the page of the folder, and closes', async () => {
    const page = await asked(tooHigh)
    await choose(page, 'songs')
    const link = region(page).get('a')
    expect(link.attributes('href')).toBe(`/library/folder?library=${library}&path=Discs+of+2009`)
    await link.trigger('click')
    await flushPromises()

    expect(page.dialog().exists()).toBe(false)
    expect(page.router.currentRoute.value).toMatchObject({
      name: 'library-folder',
      query: { library, path: 'Discs of 2009' },
    })
    expect(page.sent).toEqual([])
  })

  it('asks nothing when the server names no artist, for one song, and while it counts', async () => {
    const page = await asked(() => Response.json(some))
    await choose(page, 'songs')
    expect(said(page)).not.toContain('further down')
    expect(region(page).find('a').exists()).toBe(false)

    page.server.preview = tooHigh
    await choose(page, 'song')
    expect(said(page)).not.toContain('further down')
    await choose(page, 'songs')
    expect(said(page)).toContain(question)

    page.server.preview = () => new Promise(() => {})
    await choose(page, 'song')
    expect(said(page)).toBe('Counting the songs…')
    expect(region(page).find('a').exists()).toBe(false)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await asked(() => problem(401, 'unauthenticated'))
    page.server.signedIn = false
    await choose(page, 'songs')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('sorting what has corrections', () => {
  const asked = async () => {
    const page = await opened({ items: [discs] })
    const put = page.server.put
    page.server.put = (body) => unlessWanted(body, () => put(body) as Response)
    await press(page, 'Sort')
    await choose(page, 'left_out')
    ;(page.dialog().get('[type="submit"]').element as HTMLElement).focus()
    await save(page)

    return page
  }
  const body = { library_id: library, path: 'Discs of 2009', choice: 'left_out' }

  it('asks before they are lost, and goes back to the choice when that is not wanted', async () => {
    const page = await asked()
    expect(page.question().get('h2').text()).toBe('Lose corrections?')
    expect(page.question().text()).toContain('what was corrected in it')
    // They can be those of another administrator.
    expect(page.question().text()).not.toMatch(/\byour?\b/i)
    await answer(page, 'cancel')

    expect(page.sent).toEqual([body])
    expect(page.items()).toHaveLength(1)
    expect(page.dialog().get<HTMLInputElement>('[value="left_out"]').element.checked).toBe(true)
    expect(page.dialog().find('[role="alert"]').exists()).toBe(false)
    const button = page.dialog().get('[type="submit"]')
    expect(button.attributes('aria-disabled')).toBeUndefined()
    expect(document.activeElement).toBe(button.element)
  })

  it('does it once the user wants that', async () => {
    const page = await asked()
    await answer(page, 'confirm')

    expect(page.sent).toEqual([body, { ...body, lose_corrections: true }])
    expect(page.dialog().exists()).toBe(false)
    expect(page.messages()).toEqual(['success: Discs of 2009 is left out.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('does not ask who closed the dialog, but says that it failed', async () => {
    const page = await opened({ items: [discs] })
    let late: (response: Response) => void = () => {}
    page.server.put = () => new Promise((resolve) => (late = resolve))
    await press(page, 'Sort')
    await choose(page, 'left_out')
    await save(page)
    await press(page, 'Cancel')
    late(problem(409, 'corrections_lost', lost))
    await flushPromises()

    expect(page.question().exists()).toBe(false)
    expect(page.messages()).toEqual([`error: Sorting Discs of 2009 failed. ${lost}`])
  })
})

describe('joining to a book or course', () => {
  const pickedFrom = async (item: Item, results: Result[]) => {
    const page = await opened({ items: [item] })
    page.server.results = results
    await press(page, 'Sort')
    await choose(page, 'entry')

    return page
  }
  const titles = (page: Page) =>
    page
      .dialog()
      .findAll('[data-entries] [data-title]')
      .map((title) => title.text())
  const type = async (page: Page, words: string) => {
    await page.dialog().get('input[type="search"]').setValue(words)
    vi.advanceTimersByTime(300)
    await flushPromises()
  }

  it('lists the books and courses, and finds them by words', async () => {
    const page = await pickedFrom(discs, [
      found('Kitchen Table Chords', { person: 'Jane Example' }),
      found('Slow Course', { kind: 'course' }),
      // A file that is no entry yet, such as an e-book.
      found('Loose', { entry_id: null }),
    ])

    expect(page.searched).toEqual([
      { kind: 'book', shared: 'false' },
      { kind: 'course', shared: 'false' },
    ])
    expect(titles(page)).toEqual(['Kitchen Table Chords', 'Slow Course'])
    page.server.results = [found('Dining Table Chords')]
    await type(page, 'dining')

    expect(page.searched.slice(2)).toEqual([
      { q: 'dining', kind: 'book', shared: 'false' },
      { q: 'dining', kind: 'course', shared: 'false' },
    ])
    expect(titles(page)).toEqual(['Dining Table Chords'])
  })

  it.each([
    [false, ['Mine']],
    [true, ['Of everyone']],
  ])('of a library that is shared: %s, lists only entries like it', async (shared, listed) => {
    const page = await pickedFrom({ ...discs, shared }, [
      found('Mine'),
      found('Of everyone', { shared: true }),
    ])

    expect(titles(page)).toEqual(listed)
    expect(page.searched.map((query) => query.shared)).toEqual([String(shared), String(shared)])
  })

  it('sends the one that was chosen', async () => {
    const page = await pickedFrom(discs, [found('Kitchen Table Chords')])
    const button = page.button('Choose')!
    expect(document.getElementById(button.attributes('aria-describedby')!)!.textContent).toBe(
      'Kitchen Table Chords',
    )
    await press(page, 'Choose')
    expect(page.dialog().get('[data-chosen]').text()).toContain('Kitchen Table Chords')
    expect(document.activeElement?.textContent?.trim()).toBe('Choose another')

    await save(page)

    expect(page.sent).toEqual([
      {
        library_id: library,
        path: 'Discs of 2009',
        choice: 'entry',
        entry_id: 'id of Kitchen Table Chords',
      },
    ])
    expect(page.messages()).toEqual(['success: Discs of 2009 now belongs to A Title.'])
  })

  it('needs one', async () => {
    const page = await pickedFrom(discs, [found('Kitchen Table Chords')])
    await save(page)

    expect(page.sent).toEqual([])
    expect(page.dialog().text()).toContain('Choose a book or a course.')
    expect(document.activeElement).toBe(page.dialog().get('input[type="search"]').element)
  })

  it('says when nothing is shared yet, whatever the user has', async () => {
    const page = await pickedFrom({ ...discs, shared: true }, [found('Mine')])

    expect(page.dialog().get('[role="status"]:not([data-preview])').text()).toBe(
      'There is no shared book or course yet to join it to.',
    )
  })

  it('says when there is none', async () => {
    const page = await pickedFrom(discs, [])
    expect(page.dialog().get('[role="status"]:not([data-preview])').text()).toBe(
      'You have no book or course yet to join it to.',
    )

    await type(page, 'zither')
    expect(page.dialog().get('[role="status"]:not([data-preview])').text()).toBe(
      'No book or course found for “zither”.',
    )
  })
})

describe('what was decided', () => {
  const decisions = [
    placed('Scans', { choice: 'book', entry: { id: bookId, kind: 'book', title: 'Scans' } }),
    joined,
    placed('Takes', { choice: 'single' }),
    placed('Backup'),
    placed('Bands', { choice: 'songs' }),
    placed('Long Road', { choice: 'song' }),
  ]

  it('says what each became, with a link to the entry', async () => {
    const page = await opened({ decisions })
    await press(page, 'Show more')
    await press(page, 'Show more')

    expect(page.decided()).toEqual([
      'Scans | New book: Scans | Undo',
      'Old/Disc | Belongs to: Kitchen Table Chords | Undo',
      'Takes | Kept as single entries | Undo',
      'Backup | Left out | Undo',
      'Bands | Songs by artist | Undo',
      'Long Road | One song | Undo',
    ])
    expect(page.wrapper.get('[data-decisions] a').attributes('href')).toBe(
      `/library/entries/${bookId}`,
    )
    expect(page.button('Undo')!.attributes('aria-describedby')).toBeTruthy()
    expectNewLook(page.wrapper)
  })

  it.each([
    [[joined], 'What was decided'],
    [[], 'To sort'],
  ])('has the focus when a link leads to it, or else the title', async (decisions, focused) => {
    await opened({ decisions, address: '/library/to-sort#decided' })

    expect(document.activeElement?.textContent?.trim()).toBe(focused)
  })

  it('says which join a reading made by itself', async () => {
    const page = await opened({ decisions: [{ ...joined, automatic: true }] })

    expect(page.decided()).toEqual([
      'Old/Disc | Belongs to: Kitchen Table Chords | Joined by itself, as title and author are equal | Undo',
    ])
  })

  it('is taken back, and the folder waits again', async () => {
    const page = await opened({ decisions: [joined, placed('Backup')] })
    await press(page, 'Undo')

    expect(page.sent).toEqual([{ library_id: library, path: 'Old/Disc' }])
    expect(page.items()).toHaveLength(1)
    expect(page.decided()).toHaveLength(1)
    expect(page.unsorted.total.value).toBe(1)
    expect(page.messages()).toEqual(['success: The decision about Old/Disc is taken back.'])
    expect(document.activeElement?.textContent?.trim()).toBe('What was decided')
  })

  it('asks before corrections are lost, and changes nothing when that is not wanted', async () => {
    const page = await opened({ decisions: [decisions[0]!] })
    const undo = page.server.undo
    page.server.undo = (request) => unlessWanted(request, () => undo(request) as Response)
    await press(page, 'Undo')

    expect(page.question().text()).toContain('what was corrected in it')
    expect(page.question().text()).toContain('The files on the server stay')
    await answer(page, 'cancel')

    expect(page.question().exists()).toBe(false)
    expect(page.sent).toEqual([{ library_id: library, path: 'Scans' }])
    expect(page.decided()).toHaveLength(1)
    expect(page.messages()).toEqual([])
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.button('Undo')!.element)

    await press(page, 'Undo')
    await answer(page, 'confirm')

    expect(page.sent.slice(1)).toEqual([
      { library_id: library, path: 'Scans' },
      { library_id: library, path: 'Scans', lose_corrections: 'true' },
    ])
    expect(page.decided()).toEqual([])
    expect(page.messages()).toEqual(['success: The decision about Scans is taken back.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('says that it failed to who left the page before the question', async () => {
    const page = await opened({ decisions: [joined] })
    let late: (response: Response) => void = () => {}
    page.server.undo = () => new Promise((resolve) => (late = resolve))
    await press(page, 'Undo')
    await page.router.push('/library/entries/x')
    await flushPromises()
    late(problem(409, 'corrections_lost', lost))
    await flushPromises()

    expect(page.question().exists()).toBe(false)
    expect(page.messages()).toEqual([
      `error: Taking back the decision about Old/Disc failed. ${lost}`,
    ])
  })

  it('stays when it could not be taken back, and the page says why', async () => {
    const page = await opened({ decisions: [joined] })
    page.server.undo = () => problem(500, 'internal_error')
    await press(page, 'Undo')

    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(page.decided()).toHaveLength(1)
    expect(document.activeElement).toBe(page.button('Undo')!.element)
  })

  it('that is no more goes from the list', async () => {
    const page = await opened({ decisions: [joined] })
    page.server.undo = () => {
      page.server.decisions = []

      return problem(404, 'not_found', 'There is no decision about it.')
    }
    await press(page, 'Undo')

    expect(page.decided()).toEqual([])
    expect(page.messages()).toEqual(['error: There is no decision about it.'])
  })
})
