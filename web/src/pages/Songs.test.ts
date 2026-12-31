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
import { installUploadStub, stubSongUploads } from '../testing/uploadStub'

// The start page (004/FR-007): the songs before a search (004/FR-008), what a search shows, with the search sites and
// "New song" below it (004/FR-009), what each song has (004/FR-010), a file that goes to its song (004/FR-028), and an
// entry of the Library that becomes a song (004/US4).

type Song = components['schemas']['SongSummary']
type Result = components['schemas']['LibrarySearchResult']
type Folder = components['schemas']['LibraryName']
type Asked = Record<string, string>
type Answer = (asked: Asked) => Response | Promise<Response>

const song = (title: string, more: Partial<Song> = {}): Song => ({
  id: `id-of-${title.toLowerCase().replaceAll(' ', '-')}`,
  title,
  artist: 'The Placeholders',
  has: ['tab'],
  ...more,
})

const result = (title: string, songs: Song[] = [], more: Partial<Result> = {}): Result => ({
  entry_id: `entry-${title.toLowerCase().replaceAll(' ', '-')}`,
  kind: 'book',
  title,
  person: 'Jane Example',
  guessed: false,
  shared: false,
  missing: false,
  reason: 'name',
  file: null,
  single_file: null,
  songs: songs.map(({ id, title, artist }) => ({ id, title, artist })),
  ...more,
})

const songsAre =
  (songs: Song[], next_cursor: string | null = null, add_to: Folder[] = []): Answer =>
  () =>
    Response.json({ songs, next_cursor, add_to })

const resultsAre =
  (results: Result[], next_cursor: string | null = null): Answer =>
  () =>
    Response.json({ results, next_cursor, has_libraries: true, unreachable_libraries: [] })

const sitesAre =
  (...sites: components['schemas']['SearchSite'][]): Answer =>
  () =>
    Response.json({ sites })

const fails = () => problem(500, 'internal_error')

const longRoad = song('Long Road', { has: ['tab', 'track'] })
const blueDoor = song('Blue Door')
const tabShelf = { name: 'Tab Shelf', url: 'https://tabs.example.com/find?q={query}' }
const wideWeb = { name: 'Wide Web', url: 'https://web.example.com/?q={query}+{kind}' }

// The part below the results of each search.
const elsewhere = 'Not what you want?'

const paperLanterns: components['schemas']['Song'] = {
  id: 'new',
  title: 'Paper Lanterns',
  artist: 'The Placeholders',
  entries: [],
  links: [],
  missing: [],
  add_to: [],
  unreachable_libraries: [],
}

async function opened({
  path = '/',
  songs = songsAre([blueDoor, longRoad]),
  recent = songsAre([]),
  library = resultsAre([]),
  sites = sitesAre(tabShelf, wideWeb),
}: {
  path?: string
  songs?: Answer
  recent?: Answer
  library?: Answer
  sites?: Answer
} = {}) {
  const toasts = createToasts()
  const server = {
    songs,
    recent,
    library,
    sites,
    signedIn: true,
    // What the server answers to a new song, and what it was sent.
    created: fails as Answer,
    // What it answers for the entry of a result, and when a song gets it.
    entry: fails as Answer,
    attached: (() => Response.json(paperLanterns)) as Answer,
    sent: [] as unknown[],
  }
  const asked = { songs: [] as Asked[], recent: 0, library: [] as Asked[] }
  const queryOf = (request: Request) => Object.fromEntries(new URL(request.url).searchParams)
  const { server: uploads, routes } = stubSongUploads('new')
  const { client } = stubApi({
    ...routes,
    'GET /api/v1/me': () => (server.signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/songs': (request) => {
      asked.songs.push(queryOf(request))

      return server.songs(queryOf(request))
    },
    'GET /api/v1/songs/recent': () => {
      asked.recent++

      return server.recent({})
    },
    'GET /api/v1/library/entries': (request) => {
      asked.library.push(queryOf(request))

      return server.library(queryOf(request))
    },
    'GET /api/v1/me/search-sites': () => server.sites({}),
    'POST /api/v1/songs': async (request) => {
      server.sent.push(await request.json())

      return server.created({})
    },
    'GET /api/v1/songs/new': () => Response.json(paperLanterns),
    'GET /api/v1/library/entries/entry-road-drill': () => server.entry({}),
    'PUT /api/v1/songs/new/entries/entry-road-drill': () => {
      server.sent.push('attached')

      return server.attached({})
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

  // titles are those in the list that a heading names.
  const titles = (heading: string) => {
    const named = wrapper.findAll('h3').find((found) => found.text() === heading)
    const list = named && wrapper.find(`ul[aria-labelledby="${named.attributes('id')}"]`)

    return list?.findAll('[data-title]').map((title) => title.text())
  }

  return {
    wrapper,
    router,
    server,
    uploads,
    asked,
    titles,
    status: () => wrapper.get('[data-found]').text(),
    headings: () => wrapper.findAll('h3').map((heading) => heading.text()),
    // sites are the buttons of the search sites, as name and address.
    sites: () =>
      wrapper.findAll('a[target="_blank"]').map((one) => [one.text(), one.attributes('href')]),
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    // choose picks a file in the dialog, as the browser does it.
    async choose(file: File) {
      const input = wrapper.get<HTMLInputElement>('dialog input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
      await input.trigger('change')
      await flushPromises()
    },
    names: () =>
      ['title', 'artist'].map(
        (name) => wrapper.get<HTMLInputElement>(`dialog [name="${name}"]`).element.value,
      ),
    field: (name: string) => wrapper.get<HTMLInputElement>(`dialog [name="${name}"]`),
    async submit() {
      wrapper.get<HTMLElement>('dialog [type="submit"]').element.focus()
      await wrapper.get('dialog form').trigger('submit')
      await flushPromises()
    },
    alerts: () => wrapper.findAll('[role="alert"]').map((alert) => alert.text()),
    async search(words: string) {
      await wrapper.get('input[type="search"]').setValue(words)
      vi.advanceTimersByTime(300)
      await flushPromises()
    },
    async press(name: string) {
      const button = wrapper.findAll<HTMLElement>('button').find((found) => found.text() === name)!
      button.element.focus()
      await button.trigger('click')
      await flushPromises()
    },
  }
}

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

let media: ReturnType<typeof installMediaStub>
let upload: ReturnType<typeof installUploadStub>
beforeEach(() => {
  media = installMediaStub()
  upload = installUploadStub()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})

enableAutoUnmount(afterEach)

afterEach(() => {
  media.restore()
  upload.restore()
  vi.useRealTimers()
  document.body.innerHTML = ''
  // The address that a sign-in returns to.
  sessionStorage.clear()
})

describe('Songs before a search', () => {
  it('shows the songs opened last and below them all songs', async () => {
    const page = await opened({ recent: songsAre([longRoad]) })

    expect(page.wrapper.get('h2').text()).toBe('Songs')
    expect(page.headings()).toEqual(['Opened last', 'All songs'])
    expect(page.titles('Opened last')).toEqual(['Long Road'])
    expect(page.titles('All songs')).toEqual(['Blue Door', 'Long Road'])
    expect(page.status()).toBe('2 songs')
    expect(page.asked).toEqual({ songs: [{}], recent: 1, library: [] })
    expectNewLook(page.wrapper)
  })

  it('has no list of those opened last before one was opened', async () => {
    const page = await opened()

    expect(page.headings()).toEqual(['All songs'])
  })

  it('says of each song its artist and what it has, and leads to its page', async () => {
    const has = ['tab', 'track', 'video', 'document', 'book', 'course', 'lesson', 'link'] as const
    const { wrapper } = await opened({
      songs: songsAre([
        song('Long Road', { has: [...has] }),
        song('Untold', { artist: '', has: [] }),
      ]),
    })

    const [first, second] = wrapper.findAll('[data-song]')
    expect(first!.get('a').attributes('href')).toBe('/songs/id-of-long-road')
    expect(first!.text()).toContain('The Placeholders')
    expect(first!.findAll('[data-kind]').map((kind) => kind.text())).toEqual([
      'Tab',
      'Track',
      'Video',
      'Document',
      'Book',
      'Course',
      'Lesson',
      'Link',
    ])
    expect(second!.text()).toBe('UntoldNo artist')
  })

  it('shows more songs on demand, and goes on at the first of them', async () => {
    const page = await opened({
      songs: ({ cursor }) => (cursor ? songsAre([longRoad])({}) : songsAre([blueDoor], 'next')({})),
    })
    expect(page.status()).toBe('The first 1 song')

    await page.press('Show more songs')

    expect(page.asked.songs).toEqual([{}, { cursor: 'next' }])
    expect(page.titles('All songs')).toEqual(['Blue Door', 'Long Road'])
    expect(page.status()).toBe('2 songs')
    expect(document.activeElement?.textContent).toContain('Long Road')
    expect(page.wrapper.text()).not.toContain('Show more')
  })

  it('leads a user without any song to the layout, to To sort and to the Library', async () => {
    const page = await opened({ songs: songsAre([]) })

    expect(page.headings()).toEqual(['No songs yet'])
    expect(page.wrapper.text()).toContain('Songs/The Placeholders/Long Road.gp')
    expect(page.wrapper.get('[data-empty-action] p').text()).toBe(
      'Songs in another folder? Say so under To sort.',
    )
    const links = page.wrapper.findAll('[data-empty-action] a')
    expect(links.map((link) => [link.text(), link.attributes('href')])).toEqual([
      ['To sort', '/library/to-sort'],
      ['Go to the Library', '/library'],
    ])
    expect(page.wrapper.find('input[type="search"]').exists()).toBe(true)
  })

  it.each(['songs', 'recent'] as const)(
    'says that loading failed when that of %s did, and tries again',
    async (part) => {
      const page = await opened({ [part]: fails })
      expect(page.alerts()).toEqual(['The songs could not be loaded.'])
      expect(page.headings()).toEqual([])

      page.server[part] = songsAre([longRoad])
      await page.press('Try again')

      expect(page.alerts()).toEqual([])
      expect(page.titles('All songs')).toContain('Long Road')
      expect(document.activeElement).toBe(page.wrapper.get('h2').element)
    },
  )
})

describe('Songs in a search', () => {
  it('finds songs, and below them what else the Library has', async () => {
    const page = await opened({
      library: resultsAre([
        result('Long Road tab', [longRoad]),
        result('Roads for Guitar'),
        result('Road drill', [blueDoor, song('Untold', { artist: '' })]),
      ]),
    })
    page.server.songs = songsAre([longRoad])

    await page.search('road ')

    expect(page.router.currentRoute.value.fullPath).toBe('/?q=road')
    expect(page.asked).toEqual({ songs: [{}, { q: 'road' }], recent: 1, library: [{ q: 'road' }] })
    expect(page.headings()).toEqual(['Matching songs', 'In the Library', elsewhere])
    expect(page.titles('Matching songs')).toEqual(['Long Road'])
    // What belongs to a song that is shown is not shown again.
    expect(page.titles('In the Library')).toEqual(['Roads for Guitar', 'Road drill'])
    expect(page.status()).toBe('1 song and 2 results in the Library for “road”')

    const [book, drill] = page.wrapper.findAll('[data-results] > li')
    expect(book!.find('[data-of-song]').exists()).toBe(false)
    expect(drill!.findAll('[data-of-song]').map((name) => name.text())).toEqual([
      'Song: Blue Door, The Placeholders',
      'Song: Untold',
    ])
    expect(drill!.get('[data-of-song] a').attributes('href')).toBe('/songs/id-of-blue-door')
    expectNewLook(page.wrapper)
  })

  it('opens with the words of its address, and goes back to all songs without them', async () => {
    const page = await opened({ path: '/?q=road' })
    expect(page.asked).toEqual({ songs: [{ q: 'road' }], recent: 0, library: [{ q: 'road' }] })

    await page.router.push('/')
    await flushPromises()

    expect(page.wrapper.get<HTMLInputElement>('input').element.value).toBe('')
    expect(page.headings()).toEqual(['All songs'])
  })

  it('says what it found where only one of the two has something, or none', async () => {
    const page = await opened({ path: '/?q=road' })
    expect(page.headings()).toEqual(['Matching songs', elsewhere])
    expect(page.status()).toBe('2 songs for “road”')

    page.server.songs = songsAre([])
    page.server.library = resultsAre([result('Road drill')])
    await page.search('drill')
    expect(page.headings()).toEqual(['In the Library', elsewhere])
    expect(page.status()).toBe('No songs, but 1 result in the Library for “drill”')

    page.server.library = resultsAre([])
    await page.search('xylophone')
    expect(page.headings()).toEqual(['Nothing found for “xylophone”', elsewhere])
    expect(page.status()).toBe('Nothing found for “xylophone”')
  })

  it('goes on in the Library until something is not of the songs shown', async () => {
    const page = await opened({
      path: '/?q=road',
      library: ({ cursor }) =>
        ({
          first: resultsAre([result('Another tab', [longRoad])], 'second'),
          second: resultsAre([result('Road drill')], 'third'),
          third: resultsAre([result('A track', [longRoad])], 'fourth'),
          fourth: resultsAre([result('Road book')]),
        })[cursor ?? 'first']!({}),
    })
    expect(page.titles('In the Library')).toEqual(['Road drill'])

    await page.press('Show more from the Library')

    expect(page.asked.library.map(({ cursor }) => cursor)).toEqual([
      undefined,
      'second',
      'third',
      'fourth',
    ])
    expect(page.titles('In the Library')).toEqual(['Road drill', 'Road book'])
    expect(document.activeElement?.textContent).toContain('Road book')
  })

  it('takes away what belongs to further songs that are shown', async () => {
    const page = await opened({
      path: '/?q=road',
      songs: ({ cursor }) => (cursor ? songsAre([longRoad])({}) : songsAre([blueDoor], 'next')({})),
      library: resultsAre([result('Long Road tab', [longRoad]), result('Road drill')]),
    })
    expect(page.titles('In the Library')).toEqual(['Long Road tab', 'Road drill'])

    await page.press('Show more songs')

    expect(page.asked.songs.at(-1)).toEqual({ q: 'road', cursor: 'next' })
    expect(page.titles('In the Library')).toEqual(['Road drill'])
  })

  it('shows the songs when the Library fails, and says so', async () => {
    const page = await opened({ path: '/?q=road', library: fails })

    expect(page.titles('Matching songs')).toEqual(['Blue Door', 'Long Road'])
    expect(page.alerts()).toEqual(['The Library could not be searched.'])

    page.server.library = resultsAre([result('Road drill')])
    await page.press('Try again')
    expect(page.alerts()).toEqual([])
    expect(page.titles('In the Library')).toEqual(['Road drill'])
  })

  it('does not say that nothing was found when the Library fails', async () => {
    const page = await opened({ path: '/?q=road', songs: songsAre([]), library: fails })

    expect(page.headings()).toEqual([elsewhere])
    expect(page.status()).toBe('No songs for “road”')
    expect(page.alerts()).toEqual(['The Library could not be searched.'])
  })

  it('says at the field why the server refuses the words', async () => {
    const refuse = () => problemWithFields([{ field: 'q', message: 'Use at most 200 characters.' }])
    const page = await opened({ path: '/?q=road', songs: refuse, library: refuse })

    const field = page.wrapper.get('input[type="search"]')
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(page.status()).toBe('Use at most 200 characters.')
    expect(page.alerts()).toEqual([])
  })

  it('plays a result, also while other words are searched', async () => {
    const page = await opened({
      path: '/?q=road',
      library: resultsAre([
        result('Road drill', [], {
          kind: 'track',
          single_file: { id: 'drill', name: 'drill.mp3', opens_as: 'audio' },
        }),
      ]),
    })

    await page.press('Play')
    await page.search('other')

    expect(page.wrapper.get('audio').attributes('src')).toBe('/api/v1/library/files/drill/content')
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened()
    page.server.signedIn = false
    page.server.songs = page.server.library = () => problem(401, 'unauthenticated')

    await page.search('road')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
    expect(page.router.currentRoute.value.query).toEqual({ redirect: '/?q=road' })
  })
})

describe('what is not there', () => {
  it('is one press away at the search sites, with the words filled in', async () => {
    const page = await opened({ songs: songsAre([]) })
    expect(page.sites()).toEqual([])

    await page.search('Paper & Lanterns')

    expect(page.headings()).toEqual(['Nothing found for “Paper & Lanterns”', elsewhere])
    expect(page.sites()).toEqual([
      ['Tab Shelf', 'https://tabs.example.com/find?q=Paper%20%26%20Lanterns'],
      ['Wide Web', 'https://web.example.com/?q=Paper%20%26%20Lanterns+guitar%20tab'],
    ])
    expect(page.wrapper.get('a[target="_blank"]').attributes()).toMatchObject({
      rel: 'noopener noreferrer',
      'aria-label': 'Search Tab Shelf for “Paper & Lanterns” in a new tab',
    })
    expectNewLook(page.wrapper)
  })

  it('is searched there also below what was found, by the words in the field', async () => {
    const page = await opened({ path: '/?q=road' })
    expect(page.sites()[0]).toEqual(['Tab Shelf', 'https://tabs.example.com/find?q=road'])

    // Before the search has started.
    await page.wrapper.get('input[type="search"]').setValue('road trip ')
    expect(page.sites()[0]).toEqual(['Tab Shelf', 'https://tabs.example.com/find?q=road%20trip'])
  })

  it('can still be a new song without sites', async () => {
    const page = await opened({ path: '/?q=road', sites: sitesAre() })

    expect(page.sites()).toEqual([])
    expect(page.alerts()).toEqual([])
    expect(page.wrapper.text()).toContain('New song')
  })

  it('can still be a new song when the sites cannot be loaded, with another try', async () => {
    const page = await opened({ path: '/?q=road', sites: fails })
    expect(page.titles('Matching songs')).toHaveLength(2)
    expect(page.alerts()).toEqual(['Your search sites could not be loaded.'])
    expect(page.wrapper.text()).toContain('New song')

    page.server.sites = sitesAre(tabShelf)
    await page.press('Try again')
    expect(page.alerts()).toEqual([])
    expect(page.sites()).toHaveLength(1)
  })
})

describe('a new song', () => {
  it('has the words that were typed as its title, and is opened', async () => {
    const page = await opened({ path: '/?q=Paper Lanterns', songs: songsAre([]) })
    await page.press('New song')
    expect(page.field('title').element.value).toBe('Paper Lanterns')
    expect(document.activeElement).toBe(page.field('title').element)
    expectNewLook(page.wrapper)

    page.server.created = () => Response.json(paperLanterns, { status: 201 })
    await page.field('artist').setValue('The Placeholders')
    await page.submit()

    expect(page.server.sent).toEqual([{ title: 'Paper Lanterns', artist: 'The Placeholders' }])
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
    expect(page.wrapper.get('h2').text()).toBe('Paper Lanterns')
    expect(page.messages()).toEqual(['success: The song is added.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)

    // Coming back to it later is no action that lost the focus.
    await page.router.push('/')
    await flushPromises()
    await page.router.push('/songs/new')
    await flushPromises()
    expect(page.wrapper.get('h2').text()).toBe('Paper Lanterns')
    expect(document.activeElement).toBe(document.body)
  })

  it('leads to the song that has this name already', async () => {
    const page = await opened()
    await page.press('New song')
    expect(page.field('title').element.value).toBe('')

    page.server.created = () => Response.json(paperLanterns)
    await page.field('title').setValue('paper lanterns')
    await page.submit()

    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
    expect(page.messages()).toEqual(['info: You already have this song.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('is offered to a user without any song', async () => {
    const page = await opened({ songs: songsAre([]) })
    await page.press('New song')

    expect(page.wrapper.find('dialog[open]').exists()).toBe(true)
  })

  it('is refused at the field, or above the form', async () => {
    const page = await opened()
    await page.press('New song')
    page.server.created = () =>
      problemWithFields([{ field: 'title', message: 'Enter a title.' }], 422, 'invalid_song')
    await page.submit()
    expect(page.field('title').attributes('aria-invalid')).toBe('true')
    expect(page.wrapper.get('dialog').text()).toContain('Enter a title.')
    expect(document.activeElement).toBe(page.field('title').element)

    page.server.created = fails
    await page.submit()
    expect(page.field('title').attributes('aria-invalid')).toBeUndefined()
    expect(page.alerts()).toEqual(['Something went wrong on the server. Try again.'])
    expect(page.router.currentRoute.value.fullPath).toBe('/')
  })

  it('does not take the user away who closed the dialog, but leads there', async () => {
    const page = await opened()
    await page.press('New song')
    let release = () => {}
    page.server.created = () =>
      new Promise(
        (resolve) => (release = () => resolve(Response.json(paperLanterns, { status: 201 }))),
      )
    await page.submit()
    await page.press('Cancel')
    release()
    await flushPromises()

    expect(page.router.currentRoute.value.fullPath).toBe('/')
    expect(page.messages()).toEqual(['success: The song is added.'])
  })
})

describe('a file on the start page', () => {
  const folder = { id: 'lib-1', name: 'Guitar' }
  const tab = new File(['made up'], 'lanterns_v2.gp')
  const says = (title: string, artist: string) => Response.json({ title, artist })

  async function choosing(file: File, path = '/') {
    const page = await opened({ path, songs: songsAre([blueDoor], null, [folder]) })
    page.server.created = () => Response.json(paperLanterns, { status: 201 })
    await page.press('Add a file')
    await page.choose(file)

    return page
  }

  it('is not offered without a library that accepts files', async () => {
    const page = await opened()

    expect(page.wrapper.text()).toContain('New song')
    expect(page.wrapper.text()).not.toContain('Add a file')
  })

  it('names its song, which is opened with the file in it', async () => {
    const page = await opened({ songs: songsAre([], null, [folder]) })
    await page.press('Add a file')
    // The file comes first.
    expect(page.wrapper.find('dialog [name="title"]').exists()).toBe(false)
    await page.choose(tab)
    const [facts] = upload.uploads
    expect(facts!.request).toBe('POST /api/v1/songs/file-facts?name=lanterns_v2.gp')
    expect(facts!.file).toBe(tab)
    expect(page.names()).toEqual(['lanterns_v2', ''])
    expect(page.wrapper.get('dialog [role="status"]').text()).toBe(
      'Reading title and artist from the file…',
    )

    await facts!.answer(says('Paper Lanterns', 'The Placeholders'))
    expect(page.names()).toEqual(['Paper Lanterns', 'The Placeholders'])
    expect(page.wrapper.get('dialog [role="status"]').text()).toBe('')
    expectNewLook(page.wrapper)
    expect(page.server.sent).toEqual([])

    page.server.created = () => Response.json(paperLanterns, { status: 201 })
    await page.submit()
    expect(page.server.sent).toEqual([{ title: 'Paper Lanterns', artist: 'The Placeholders' }])
    expect(page.uploads.starts).toEqual([
      { library_id: 'lib-1', name: 'lanterns_v2.gp', size: tab.size },
    ])
    await upload.uploads[1]!.answer(page.uploads.state(1, paperLanterns))

    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
    expect(page.messages()).toEqual(['success: The file is added.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('is offered below a search, too', async () => {
    const page = await choosing(tab, '/?q=lanterns')

    expect(page.names()).toEqual(['lanterns_v2', ''])
  })

  it.each([
    ['cannot be asked', new File(['x'], 'Paper Lanterns.gp5')],
    ['fails to say', new File(['x'], 'Paper Lanterns.gp')],
  ])('proposes its name when it %s', async (_, file) => {
    const page = await choosing(file)
    await upload.uploads[0]?.answer(problem(500, 'internal_error'))

    expect(page.names()).toEqual(['Paper Lanterns', ''])
    expect(page.alerts()).toEqual([])
  })

  it('does not write over what the user typed, but over what another file proposed', async () => {
    const page = await choosing(tab)
    await page.field('artist').setValue('Jane Example')
    await upload.uploads[0]!.answer(says('Paper Lanterns', 'The Placeholders'))
    expect(page.names()).toEqual(['Paper Lanterns', 'Jane Example'])

    await page.choose(new File(['x'], 'Blue Door.pdf'))
    expect(page.names()).toEqual(['Blue Door', 'Jane Example'])
  })

  it('takes nothing from a file that was replaced by another', async () => {
    const page = await choosing(tab)
    await page.choose(new File(['x'], 'Blue Door.pdf'))

    expect(upload.uploads[0]!.aborted).toBe(true)
    expect(page.names()).toEqual(['Blue Door', ''])
    expect(page.wrapper.get('dialog [role="status"]').text()).toBe('')
  })

  it('needs a title and an artist', async () => {
    const page = await choosing(new File(['x'], 'Blue Door.pdf'))
    await page.submit()
    expect(page.field('artist').attributes('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(page.field('artist').element)

    await page.field('title').setValue(' ')
    await page.submit()
    expect(document.activeElement).toBe(page.field('title').element)
    expect(page.server.sent).toEqual([])
  })

  it('is not sent when the song is refused, at the field', async () => {
    const page = await choosing(new File(['x'], 'Blue Door.pdf'))
    await page.field('artist').setValue('The Placeholders')
    page.server.created = () =>
      problemWithFields([{ field: 'artist', message: 'Too long.' }], 422, 'invalid_song')
    await page.submit()

    expect(page.wrapper.get('dialog[open]').text()).toContain('Too long.')
    expect(document.activeElement).toBe(page.field('artist').element)
    expect(upload.uploads).toEqual([])
  })

  it('leaves the song when it is refused, says so, and can be sent again', async () => {
    const page = await choosing(new File(['x'], 'Paper Lanterns.pdf'))
    await page.field('artist').setValue('The Placeholders')
    await page.submit()
    await upload.uploads[0]!.answer(problem(409, 'library_not_writable', 'The disk is full.'))

    expect(page.alerts()).toEqual(['The disk is full.'])
    expect(page.wrapper.get('dialog[open]').text()).toContain(
      'The song is there now, without the file.',
    )
    // The list behind the dialog has the song.
    expect(page.asked.songs).toHaveLength(2)

    page.server.created = () => Response.json(paperLanterns)
    await page.submit()
    await upload.uploads[1]!.answer(page.uploads.state(1, paperLanterns))
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
  })

  it('is not sent after the dialog was closed while the song was made', async () => {
    const page = await choosing(new File(['x'], 'Paper Lanterns.pdf'))
    await page.field('artist').setValue('The Placeholders')
    let release = () => {}
    page.server.created = () =>
      new Promise((resolve) => (release = () => resolve(Response.json(paperLanterns))))
    await page.submit()
    await page.wrapper.get('dialog [aria-label="Close"]').trigger('click')
    release()
    await flushPromises()

    expect(upload.uploads).toEqual([])
    expect(page.router.currentRoute.value.fullPath).toBe('/')
    // The song was made all the same, so the list is loaded again.
    expect(page.asked.songs).toHaveLength(2)
  })

  it('that is in the folder already leads to its song', async () => {
    const page = await choosing(new File(['x'], 'Paper Lanterns.pdf'))
    await page.field('artist').setValue('The Placeholders')
    await page.submit()
    await upload.uploads[0]!.answer(problem(500, 'internal_error', 'It is in the folder.'))
    expect(page.alerts()).toEqual(['It is in the folder.'])

    await page.press('Go to the song')
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })
})

describe('a result that becomes a song', () => {
  const drill = result('Road Drill', [], { kind: 'track', person: 'The Placeholders' })
  const rows = (page: Awaited<ReturnType<typeof opened>>) =>
    page.wrapper.findAll('[data-results] li')
  const makeIt = async (page: Awaited<ReturnType<typeof opened>>) => {
    const button = page.wrapper.get<HTMLElement>('[aria-label="Make it a song: Road Drill"]')
    button.element.focus()
    await button.trigger('click')
    await flushPromises()

    return button
  }
  const searched = async (...results: Result[]) => {
    const page = await opened({
      path: '/?q=road',
      songs: songsAre([]),
      library: resultsAre(results),
    })
    page.server.entry = () => Response.json({ ...drill, songs: [] })

    return page
  }

  it('is a tab, track, video or document without a song', async () => {
    const page = await searched(
      drill,
      ...(['tab', 'video', 'document', 'book', 'course'] as const).map((kind) =>
        result(`Road ${kind}`, [], { kind }),
      ),
      result('Road File', [], { kind: 'tab', entry_id: null }),
      result('Road Solo', [longRoad], { kind: 'tab' }),
    )

    expect(
      rows(page).map((row) => row.find('button[aria-label^="Make it a song"]').exists()),
    ).toEqual([true, true, true, true, false, false, false, false])
    expectNewLook(page.wrapper)
  })

  it('leads to the song', async () => {
    const page = await searched(drill)
    page.server.created = () => Response.json(paperLanterns, { status: 201 })
    await makeIt(page)

    expect(page.server.sent).toEqual([
      { title: 'Road Drill', artist: 'The Placeholders' },
      'attached',
    ])
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  // The songs and the Library are asked side by side, so a result can lack a song that a reading just made.
  it('leads to the song that it has by now', async () => {
    const page = await searched(drill)
    page.server.entry = () => Response.json({ ...drill, songs: [paperLanterns] })
    await makeIt(page)

    expect(page.server.sent).toEqual([])
    expect(page.router.currentRoute.value.fullPath).toBe('/songs/new')
  })

  it('says at its row what did not work', async () => {
    const page = await searched(result('Road Tab', [], { kind: 'tab' }), drill)
    page.server.created = () => problem(409, 'too_many', 'You have the most songs allowed.')
    const button = await makeIt(page)

    expect(rows(page)[0]!.find('[role="alert"]').exists()).toBe(false)
    expect(rows(page)[1]!.get('[role="alert"]').text()).toBe('You have the most songs allowed.')
    expect(document.activeElement).toBe(button.element)
  })

  it('that is no more has the search run again', async () => {
    const page = await searched(drill)
    page.server.entry = () => problem(404, 'not_found', 'No entry has this ID.')
    page.server.library = resultsAre([])
    await makeIt(page)

    expect(page.messages()).toEqual(['error: No entry has this ID.'])
    expect(rows(page)).toHaveLength(0)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('leads nowhere when other words were searched meanwhile', async () => {
    const page = await searched(drill)
    let release = () => {}
    page.server.created = () =>
      new Promise(
        (resolve) => (release = () => resolve(Response.json(paperLanterns, { status: 201 }))),
      )
    const button = await makeIt(page)
    expect(button.attributes('aria-disabled')).toBe('true')
    await page.search('lanterns')
    release()
    await flushPromises()

    expect(page.router.currentRoute.value.fullPath).toBe('/?q=lanterns')
    expect(page.messages()).toEqual(['success: The song is added.'])
  })
})
