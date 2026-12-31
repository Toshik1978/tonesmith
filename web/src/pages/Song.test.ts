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

// The page of a song: everything that it has (004/FR-011), what it does not have, with the search sites there
// (004/FR-012), links that the user adds, changes and deletes (004/FR-013) and that open outside of ToneSmith
// (004/FR-014), files that the user adds (004/FR-018), and what else the user changes: the names, what is attached from
// the Library, and that there is the song (004/FR-004, 004/FR-005).

type Song = components['schemas']['Song']
type SongEntry = components['schemas']['SongEntry']
type SongLink = components['schemas']['SongLink']
type Site = components['schemas']['SearchSite']
type Result = components['schemas']['LibrarySearchResult']
type Answer = () => Response | Promise<Response>

const entry = (
  kind: SongEntry['kind'],
  name: string,
  opens_as: components['schemas']['LibraryOpensAs'],
  more: Partial<SongEntry> = {},
): SongEntry => ({
  entry_id: `entry-${name}`,
  kind,
  title: 'Long Road',
  person: 'The Placeholders',
  guessed: false,
  shared: false,
  missing: false,
  reason: null,
  file: null,
  single_file: { id: `file-${name}`, name, opens_as },
  file_name: name,
  tuning: '',
  note: '',
  automatic: true,
  ...more,
})

const book: SongEntry = entry('book', '', 'pdf', {
  entry_id: 'entry-book',
  title: 'Forty Roads',
  person: 'Jane Example',
  single_file: null,
  note: 'page 42',
})

const link = (more: Partial<SongLink> = {}): SongLink => ({
  id: 'link-1',
  url: 'https://tabs.example.com/long-road',
  kind: 'tab',
  name: 'With the solo',
  ...more,
})

const longRoad: Song = {
  id: '7',
  title: 'Long Road',
  artist: 'The Placeholders',
  entries: [],
  links: [],
  missing: [],
  add_to: [],
  unreachable_libraries: [],
}

const answerWith =
  (more: Partial<Song> = {}): Answer =>
  () =>
    Response.json({ ...longRoad, ...more })

const guitar: Site = { name: 'Tab Shelf', url: 'https://tabs.example.com/find?q={query}' }
const web: Site = { name: 'Wide Web', url: 'https://web.example.com/?q={query}+{kind}' }

const sitesAre =
  (...sites: Site[]): Answer =>
  () =>
    Response.json({ sites })

async function opened(answer: Answer, sites = sitesAre(guitar, web)) {
  const toasts = createToasts()
  const server = {
    answer,
    sites,
    // What the server answers to a change, and what it was sent.
    changed: answerWith(),
    sent: [] as { request: string; body?: unknown }[],
    other: answerWith({ id: '8', title: 'Blue Door', artist: '' }),
    signedIn: true,
    // What the Library finds, whether there is more, and what it was asked.
    results: [] as Result[],
    more: false,
    searched: [] as Record<string, string>[],
  }
  const change = async (request: Request) => {
    const text = await request.text()
    server.sent.push({
      request: `${request.method} ${new URL(request.url).pathname}`,
      ...(text ? { body: JSON.parse(text) } : {}),
    })

    return server.changed()
  }
  const { server: uploads, routes } = stubSongUploads('7')
  const { client, fetch } = stubApi({
    ...routes,
    'GET /api/v1/me': () => (server.signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/songs/7': () => server.answer(),
    'GET /api/v1/songs/8': () => server.other(),
    'GET /api/v1/me/search-sites': () => server.sites(),
    'POST /api/v1/songs/7/links': change,
    'PATCH /api/v1/songs/7/links/link-1': change,
    'DELETE /api/v1/songs/7/links/link-1': change,
    'PATCH /api/v1/songs/7': change,
    'DELETE /api/v1/songs/7': change,
    'PUT /api/v1/songs/7/entries/entry-lead.gp': change,
    'DELETE /api/v1/songs/7/entries/entry-lead.gp': change,
    'PUT /api/v1/songs/7/entries/entry-book': change,
    'GET /api/v1/library/entries': ({ url }) => {
      server.searched.push(Object.fromEntries(new URL(url).searchParams))

      return Response.json({
        results: server.results,
        next_cursor: server.more ? 'more' : null,
        has_libraries: true,
        unreachable_libraries: [],
      })
    },
    'GET /api/v1/songs': () => Response.json({ songs: [], next_cursor: null, add_to: [] }),
    'GET /api/v1/songs/recent': () => Response.json({ songs: [] }),
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/songs/7')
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

  // button finds one by the name that a screen reader says.
  const button = (name: string) =>
    wrapper
      .findAll<HTMLElement>('button')
      .find((one) => (one.attributes('aria-label') ?? one.text()) === name)!

  return {
    wrapper,
    router,
    server,
    uploads,
    button,
    dialog: () => wrapper.get('dialog[open]'),
    // choose picks a file in the dialog, as the browser does it.
    async choose(file?: File) {
      const input = wrapper.get<HTMLInputElement>('dialog input[type="file"]')
      Object.defineProperty(input.element, 'files', {
        value: file ? [file] : [],
        configurable: true,
      })
      await input.trigger('change')
      await flushPromises()
    },
    async press(name: string) {
      const found = button(name)
      found.element.focus()
      await found.trigger('click')
      await flushPromises()
    },
    async fill(values: Record<string, string>) {
      for (const [name, value] of Object.entries(values)) {
        await wrapper.get(`dialog [name="${name}"]`).setValue(value)
      }
    },
    async submit() {
      wrapper.get<HTMLElement>('dialog [type="submit"]').element.focus()
      await wrapper.get('dialog form').trigger('submit')
      await flushPromises()
    },
    shown: () =>
      Object.fromEntries(
        wrapper
          .findAll<HTMLInputElement>('dialog [name]')
          .map((field) => [field.attributes('name'), field.element.value]),
      ),
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    loads: () =>
      fetch.mock.calls.filter(
        ([{ method, url }]) => method === 'GET' && new URL(url).pathname === '/api/v1/songs/7',
      ).length,
    // blocks are the things that the song has, as text; headings those of the parts.
    blocks: () => wrapper.findAll('[data-thing]').map((block) => block.text()),
    headings: () => wrapper.findAll('h3').map((heading) => heading.text()),
    missing: () => wrapper.findAll('[data-missing]').map((outline) => outline.text()),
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
})

enableAutoUnmount(afterEach)

afterEach(() => {
  media.restore()
  upload.restore()
  document.body.innerHTML = ''
})

describe('what a song has', () => {
  it('is listed in the order of the server, each with its kind', async () => {
    const { wrapper, blocks, headings } = await opened(
      answerWith({
        entries: [
          entry('tab', 'lead.gp', 'download', { tuning: 'Drop D' }),
          entry('tab', 'rhythm.gp', 'download'),
          entry('track', 'slow.mp3', 'audio'),
          entry('video', 'take.mp4', 'video'),
          entry('document', 'sheet.pdf', 'pdf'),
          book,
          { ...book, entry_id: 'entry-course', kind: 'course', title: 'First Roads', note: '' },
        ],
        links: [link(), link({ id: 'link-2', kind: 'page', name: '' })],
      }),
    )

    expect(wrapper.get('h2').text()).toBe('Long Road')
    expect(wrapper.text()).toContain('The Placeholders')
    expect(headings()).toEqual(['What you have'])
    const all = blocks()
    expect(
      all.map((text) => /^(Tab|Track|Video|Document|Book|Course|Link)/.exec(text)?.[0]),
    ).toEqual(['Tab', 'Tab', 'Track', 'Video', 'Document', 'Book', 'Course', 'Tab', 'Link'])
    expect(all[0]).toContain('lead.gp')
    expect(all[0]).toContain('Tuning: Drop D')
    expect(all[1]).not.toContain('Tuning')
    expect(all[5]).toContain('Jane Example')
    expect(all[5]).toContain('Note: page 42')
    expect(all[6]).not.toContain('Note')
    expectNewLook(wrapper)
  })

  it('is downloaded, played or opened with one press', async () => {
    const { wrapper } = await opened(
      answerWith({
        entries: [
          entry('tab', 'lead.gp', 'download'),
          entry('track', 'slow.mp3', 'audio'),
          entry('document', 'sheet.pdf', 'pdf'),
        ],
      }),
    )

    expect(wrapper.get('a[aria-label="Download lead.gp"]').attributes()).toMatchObject({
      href: '/api/v1/library/files/file-lead.gp/content?download=true',
      download: '',
    })
    expect(wrapper.get('a[aria-label="Open sheet.pdf in a new tab"]').attributes('href')).toBe(
      '/api/v1/library/files/file-sheet.pdf/content',
    )

    const play = wrapper.get<HTMLElement>('button[aria-label="Play slow.mp3"]')
    play.element.focus()
    await play.trigger('click')
    expect(wrapper.get('audio').attributes('src')).toBe(
      '/api/v1/library/files/file-slow.mp3/content',
    )
    expect(media.play).toHaveBeenCalledOnce()
    expect(wrapper.findAll('[data-thing]')[1]!.text()).toContain('In the player')

    await wrapper.get('button[aria-label="Close the player"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('audio').exists()).toBe(false)
    expect(document.activeElement).toBe(play.element)
  })

  it('leads to the Library for a book and a course', async () => {
    const { wrapper } = await opened(answerWith({ entries: [book] }))

    const title = wrapper.get('[data-thing] a')
    expect(title.text()).toBe('Forty Roads')
    expect(title.attributes('href')).toBe('/library/entries/entry-book')
    expect(wrapper.find('[data-status]').exists()).toBe(false)
  })

  it('is shown as missing when its file is, with the way to its entry', async () => {
    const { wrapper } = await opened(
      answerWith({
        entries: [entry('tab', 'lead.gp', 'download', { single_file: null, missing: true })],
        missing: ['tab'],
      }),
    )

    expect(wrapper.get('[data-status]').text()).toContain('Missing')
    const title = wrapper.get('[data-thing] a')
    expect(title.text()).toBe('lead.gp')
    expect(title.attributes('href')).toBe('/library/entries/entry-lead.gp')
  })

  it('leads to the entry when its file is there more than once', async () => {
    const { wrapper } = await opened(
      answerWith({ entries: [entry('tab', 'lead.gp', 'download', { single_file: null })] }),
    )

    expect(wrapper.get('[data-thing] a').attributes('href')).toBe('/library/entries/entry-lead.gp')
    expect(wrapper.get('[data-status]').text()).toContain('more than once')
    expect(wrapper.text()).not.toContain('Missing')
  })

  it('has the title of an entry without a file', async () => {
    const { wrapper } = await opened(
      answerWith({
        entries: [entry('tab', '', 'download', { single_file: null, title: 'An Old Tab' })],
      }),
    )

    expect(wrapper.get('[data-thing] a').text()).toBe('An Old Tab')
    expect(wrapper.find('[data-status]').exists()).toBe(false)
  })
})

describe('a link of a song', () => {
  it('opens in a new tab, tells the other site nothing, and names its host', async () => {
    const { wrapper } = await opened(
      answerWith({
        links: [link(), link({ id: 'link-2', name: '', url: 'http://www.example.com:8080/a?b#c' })],
      }),
    )

    const [named, unnamed] = wrapper.findAll('[data-thing]')
    expect(named!.get('a').attributes()).toMatchObject({
      href: 'https://tabs.example.com/long-road',
      target: '_blank',
      rel: 'noopener noreferrer',
      'aria-label': 'Open With the solo at tabs.example.com in a new tab',
    })
    expect(named!.get('a').text()).toBe('With the solo')
    expect(named!.text()).toContain('tabs.example.com')
    expect(unnamed!.get('a').text()).toBe('www.example.com:8080')
    expect(unnamed!.get('a').attributes('aria-label')).toBe(
      'Open www.example.com:8080 in a new tab',
    )
    // The host is said once.
    expect(unnamed!.text().split('www.example.com:8080')).toHaveLength(2)
  })

  it.each([
    'javascript:alert(1)',
    ' JavaScript:alert(1)',
    'data:text/html,hello',
    'file:///x',
    'x',
  ])('is only text when its address is not one of the web: %s', async (url) => {
    const { wrapper } = await opened(
      answerWith({ links: [link({ url }), link({ id: 'link-2', url, name: '' })] }),
    )

    const [named, unnamed] = wrapper.findAll('[data-thing]')
    expect(named!.text()).toContain('With the solo')
    expect(unnamed!.text()).toContain(url.trim())
    expect(wrapper.find('[data-thing] a').exists()).toBe(false)
  })
})

describe('what a song does not have', () => {
  it('is said for each kind, with the search sites and a way to keep a link', async () => {
    const { wrapper, headings, missing } = await opened(
      answerWith({ missing: ['tab', 'track', 'lesson'] }),
    )

    expect(headings()).toEqual(['What is missing'])
    expect(missing()).toEqual([
      expect.stringMatching(/^Tab\s*You have no tab for this song\./),
      expect.stringMatching(/^Track\s*You have no track for this song\./),
      expect.stringMatching(/^Lesson\s*You have no lesson for this song\. .*video, book or course/),
    ])
    const links = wrapper.findAll('[data-missing]').map((one) => one.findAll('a'))
    expect(links.map((all) => all.map((one) => one.text()))).toEqual(
      Array(3).fill(['Tab Shelf', 'Wide Web']),
    )
    // Artist and title are filled in, and what is missing.
    expect(links.map(([, wide]) => wide!.attributes('href'))).toEqual(
      ['guitar%20tab', 'backing%20track', 'guitar%20lesson'].map(
        (kind) => `https://web.example.com/?q=The%20Placeholders%20Long%20Road+${kind}`,
      ),
    )
    expect(links[1]![0]!.attributes()).toMatchObject({
      href: 'https://tabs.example.com/find?q=The%20Placeholders%20Long%20Road',
      target: '_blank',
      rel: 'noopener noreferrer',
      'aria-label': 'Search Tab Shelf for a backing track in a new tab',
    })
    expect(missing().every((text) => text.includes('Add a link'))).toBe(true)
    expectNewLook(wrapper)
  })

  it('is searched by the title alone when the song has no artist', async () => {
    const { wrapper } = await opened(answerWith({ artist: '', missing: ['tab'] }))

    expect(wrapper.get('[data-missing] a').attributes('href')).toBe(
      'https://tabs.example.com/find?q=Long%20Road',
    )
  })

  it('has no button for a site that is not one of the web, or without sites', async () => {
    const { wrapper } = await opened(
      answerWith({ missing: ['tab'] }),
      sitesAre({ name: 'Odd', url: 'javascript:alert("{query}")' }),
    )

    expect(wrapper.find('[data-missing] a').exists()).toBe(false)
    expect(wrapper.find('[data-missing] ul').exists()).toBe(false)
  })

  it('is shown without the sites when they cannot be loaded, with another try', async () => {
    const { wrapper, server, missing, press } = await opened(answerWith({ missing: ['tab'] }), () =>
      problem(500, 'internal_error'),
    )
    expect(missing()).toHaveLength(1)
    expect(wrapper.get('[role="alert"]').text()).toBe('Your search sites could not be loaded.')

    server.sites = sitesAre(guitar)
    await press('Try again')

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('[data-missing] a').text()).toBe('Tab Shelf')
  })

  it('is not mentioned when nothing is missing', async () => {
    const { headings } = await opened(
      answerWith({ entries: [entry('tab', 'lead.gp', 'download')] }),
    )

    expect(headings()).toEqual(['What you have'])
  })
})

describe('the links of a song', () => {
  const change = 'Change With the solo'
  const remove = 'Delete With the solo'

  it('are added, and what the server answers is shown', async () => {
    const page = await opened(answerWith({ missing: ['tab'] }))
    await page.press('Add a link')
    expect(page.wrapper.get('dialog[open] h2').text()).toBe('Add a link')
    expect(page.shown()).toEqual({ url: '', kind: 'tab', name: '' })
    expect(document.activeElement).toBe(page.wrapper.get('[name="url"]').element)
    expectNewLook(page.wrapper)

    page.server.changed = answerWith({ links: [link()] })
    await page.fill({ url: 'https://tabs.example.com/long-road', name: 'With the solo' })
    await page.submit()

    expect(page.server.sent).toEqual([
      {
        request: 'POST /api/v1/songs/7/links',
        body: { url: 'https://tabs.example.com/long-road', kind: 'tab', name: 'With the solo' },
      },
    ])
    expect(page.blocks()).toEqual([expect.stringContaining('With the solo')])
    expect(page.missing()).toEqual([])
    expect(page.loads()).toBe(1)
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.messages()).toEqual(['success: The link is added.'])
    expect(document.activeElement).toBe(page.button('Add a link').element)
  })

  it('start with the kind that is missing where they are added', async () => {
    const page = await opened(answerWith({ missing: ['track', 'lesson'] }))
    await page.press('Add a link to a track')
    expect(page.shown().kind).toBe('track')
    await page.press('Cancel')
    await page.press('Add a link to a lesson')
    expect(page.shown().kind).toBe('lesson')

    // What is missing goes with the answer, and its button with it.
    page.server.changed = answerWith({ links: [link({ kind: 'lesson' })], missing: ['track'] })
    await page.submit()
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('are changed', async () => {
    const page = await opened(answerWith({ links: [link()] }))
    await page.press(change)
    expect(page.shown()).toEqual({
      url: 'https://tabs.example.com/long-road',
      kind: 'tab',
      name: 'With the solo',
    })

    page.server.changed = answerWith({ links: [link({ kind: 'lesson', name: 'Slowly' })] })
    await page.fill({ kind: 'lesson', name: 'Slowly' })
    await page.submit()

    expect(page.server.sent).toEqual([
      {
        request: 'PATCH /api/v1/songs/7/links/link-1',
        body: { url: 'https://tabs.example.com/long-road', kind: 'lesson', name: 'Slowly' },
      },
    ])
    expect(page.blocks()).toEqual([expect.stringMatching(/^Lesson\s*Slowly/)])
    expect(page.messages()).toEqual(['success: The link is changed.'])
    expect(document.activeElement).toBe(page.button('Change Slowly').element)
  })

  it('are deleted after a question', async () => {
    const page = await opened(answerWith({ links: [link()] }))
    await page.press(remove)
    expect(page.wrapper.get('dialog[open]').text()).toContain('Delete With the solo?')
    expect(page.server.sent).toEqual([])

    page.server.changed = answerWith({ missing: ['tab'] })
    await page.press('Delete link')

    expect(page.server.sent).toEqual([{ request: 'DELETE /api/v1/songs/7/links/link-1' }])
    expect(page.blocks()).toEqual([])
    expect(page.missing()).toHaveLength(1)
    expect(page.messages()).toEqual(['success: The link is deleted.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('are asked about by the site when they have no name', async () => {
    const page = await opened(answerWith({ links: [link({ name: '' })] }))
    await page.press('Delete tabs.example.com')

    expect(page.dialog().text()).toContain('Delete tabs.example.com?')
  })

  it('are refused at the field, and what was typed stays', async () => {
    const page = await opened(answerWith())
    await page.press('Add a link')
    page.server.changed = () =>
      problemWithFields([{ field: 'url', message: 'Enter an address.' }], 422, 'invalid_link')
    await page.fill({ url: 'javascript:alert(1)' })
    await page.submit()

    const field = page.wrapper.get('[name="url"]')
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(page.dialog().text()).toContain('Enter an address.')
    expect(page.shown().url).toBe('javascript:alert(1)')
    expect(document.activeElement).toBe(field.element)
  })

  it('say why the server refuses one more', async () => {
    const page = await opened(answerWith())
    await page.press('Add a link')
    page.server.changed = () => problem(409, 'too_many', 'This song has the most links allowed.')
    await page.submit()

    expect(page.wrapper.get('dialog [role="alert"]').text()).toBe(
      'This song has the most links allowed.',
    )
  })

  it('stay when deleting fails, and say so', async () => {
    const page = await opened(answerWith({ links: [link()] }))
    await page.press(remove)
    page.server.changed = () => problem(500, 'internal_error')
    await page.press('Delete link')

    expect(page.wrapper.get('[data-thing] [role="alert"]').text()).toContain('Try again')
    expect(document.activeElement).toBe(page.button(remove).element)
  })

  it.each([
    ['changed', change, 'Save link'],
    ['deleted', remove, 'Delete link'],
  ])('that are gone meanwhile are not %s, and the page is loaded again', async (_, start, go) => {
    const page = await opened(answerWith({ links: [link()] }))
    await page.press(start)
    page.server.answer = answerWith({ missing: ['tab'] })
    page.server.changed = () => problem(404, 'not_found', 'This song has no link with this ID.')
    await (go === 'Save link' ? page.submit() : page.press(go))

    expect(page.messages()).toEqual(['error: This song has no link with this ID.'])
    expect(page.blocks()).toEqual([])
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('do not bring back a song that was left while the answer was awaited', async () => {
    const page = await opened(answerWith())
    await page.press('Add a link')
    let release = () => {}
    page.server.changed = () =>
      new Promise((resolve) => (release = () => resolve(answerWith({ links: [link()] })())))
    await page.submit()

    await page.router.push('/songs/8')
    await flushPromises()
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    release()
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Blue Door')
    expect(page.messages()).toEqual(['success: The link is added.'])
  })
})

describe('a file for a song', () => {
  beforeEach(() => void vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] }))
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })
  const wait = async (seconds: number) => {
    await vi.advanceTimersByTimeAsync(seconds * 1000)
    await flushPromises()
  }
  // The attempts after a lost connection, all of them.
  const allAttempts = 19

  const guitarFolder = { id: 'lib-1', name: 'Guitar' }
  const bandFolder = { id: 'lib-2', name: 'Band' }
  const lead = new File(['made up'], 'lead.gp')
  const large = (name: string, size: number) =>
    Object.defineProperty(new File([], name), 'size', { value: size })

  // sending has a file on its way.
  async function sending(more: Partial<Song> = {}) {
    const page = await opened(answerWith({ add_to: [guitarFolder], ...more }))
    await page.press('Add a file')
    await page.choose(lead)
    await page.submit()

    return { ...page, sent: upload.uploads[0]! }
  }
  const status = (page: { wrapper: { get: (selector: string) => { text: () => string } } }) =>
    page.wrapper.get('dialog [role="status"]').text()
  const alert = (page: { wrapper: { get: (selector: string) => { text: () => string } } }) =>
    page.wrapper.get('dialog [role="alert"]').text()

  it('is not offered without a library that accepts files', async () => {
    const { button, wrapper } = await opened(answerWith())

    expect(button('Add a file')).toBeUndefined()
    expect(button('Add a link')).toBeDefined()
    expect(wrapper.text()).not.toContain('needs an artist')
  })

  it('needs an artist, and the page says so to a user who could add files', async () => {
    const { button, wrapper } = await opened(answerWith({ artist: '', add_to: [guitarFolder] }))

    expect(button('Add a file')).toBeUndefined()
    expect(wrapper.text()).toContain('A song needs an artist before files can be added to it.')
    expect(wrapper.text()).toContain('“Correct”')
  })

  it('is not mentioned to a user without such a library, also when there is no artist', async () => {
    const { button, wrapper } = await opened(answerWith({ artist: '' }))

    expect(button('Add a file')).toBeUndefined()
    expect(wrapper.text()).not.toContain('needs an artist')
  })

  it('is sent to the only library, which is named, and is on the page at once', async () => {
    const page = await opened(answerWith({ missing: ['tab'], add_to: [guitarFolder] }))
    await page.press('Add a file')
    expect(page.dialog().get('h2').text()).toBe('Add a file')
    expect(page.dialog().text()).toContain('Guitar')
    expect(page.dialog().find('select').exists()).toBe(false)
    expect(page.dialog().find('[name="title"]').exists()).toBe(false)
    const input = page.dialog().get('input[type="file"]')
    expect(input.attributes('accept')).toBeUndefined()
    expect(document.activeElement).toBe(input.element)
    expectNewLook(page.wrapper)

    await page.choose(lead)
    await page.submit()
    const sent = upload.uploads[0]!
    expect(page.uploads.starts).toEqual([{ library_id: 'lib-1', name: 'lead.gp', size: 7 }])
    expect(sent.request).toBe('POST /api/v1/song-uploads/u1/parts?offset=0')
    expect(sent.file).toHaveProperty('size', 7)
    expect(status(page)).toBe('Sending the file…')
    expect(page.dialog().get('[type="submit"]').attributes('aria-disabled')).toBe('true')

    // The numbers are not read out: the status stays as it is until all has gone out.
    await sent.sent(45)
    expect(page.dialog().get('progress').attributes('value')).toBe('0.45')
    expect(page.dialog().text()).toContain('45%')
    expect(status(page)).toBe('Sending the file…')
    await sent.sent(100)
    expect(status(page)).toBe('The file is sent. Adding it to the song…')

    await sent.answer(page.uploads.state(7, withFile))
    expect(page.blocks()).toEqual([expect.stringContaining('lead.gp')])
    expect(page.missing()).toEqual([])
    expect(page.loads()).toBe(1)
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.messages()).toEqual(['success: The file is added.'])
    expect(document.activeElement).toBe(page.button('Add a file').element)
  })

  it('goes to the library that the user chooses among several', async () => {
    const page = await opened(answerWith({ add_to: [bandFolder, guitarFolder] }))
    await page.press('Add a file')
    const choice = page.dialog().get<HTMLSelectElement>('select')
    expect(choice.findAll('option').map((one) => one.text())).toEqual(['Band', 'Guitar'])
    await choice.setValue('lib-2')
    await choice.setValue('lib-1')
    await page.choose(lead)
    await page.submit()

    expect(page.uploads.starts).toMatchObject([{ library_id: 'lib-1' }])
  })

  it.each([
    ['nothing', undefined, 'Choose a file.'],
    ['another kind', new File(['x'], 'songs.zip'), 'Only tabs, tracks, videos and documents'],
    ['an empty file', new File([], 'lead.gp'), 'The file is empty.'],
    ['one above the limit', large('take.mp4', 500_000_001), 'larger than 500 MB'],
  ])('is not sent when it is %s', async (_, file, says) => {
    const page = await opened(answerWith({ add_to: [guitarFolder] }))
    await page.press('Add a file')
    await page.choose(file)
    await page.submit()

    const input = page.dialog().get('input[type="file"]')
    expect(input.attributes('aria-invalid')).toBe('true')
    const [error] = input.attributes('aria-describedby')!.split(' ')
    expect(page.wrapper.get(`[id="${error}"]`).text()).toContain(says)
    expect(document.activeElement).toBe(input.element)
    expect(upload.uploads).toEqual([])
  })

  it('can be stopped, and sent again', async () => {
    const page = await sending()
    await page.press('Stop sending')

    expect(page.sent.aborted).toBe(true)
    expect(status(page)).toBe('Sending was stopped. The file was not added.')
    expect(page.dialog().find('progress').exists()).toBe(false)
    expect(document.activeElement?.textContent?.trim()).toBe('Cancel')
    expect(page.uploads.asked).toEqual(['start', 'stop'])

    await page.submit()
    expect(page.uploads.asked).toEqual(['start', 'stop', 'start'])
    expect(status(page)).toBe('Sending the file…')
  })

  it('is not sent on when the dialog is closed, and nothing of it is in a later one', async () => {
    const page = await sending()
    await page.wrapper.get('dialog [aria-label="Close"]').trigger('click')
    await flushPromises()

    expect(page.sent.aborted).toBe(true)
    expect(page.uploads.asked).toEqual(['start', 'stop'])
    expect(page.messages()).toEqual(['info: Sending was stopped. The file was not added.'])
    expect(page.loads()).toBe(1)
    await page.press('Add a file')
    expect(status(page)).toBe('')
    expect(page.dialog().find('[role="alert"]').exists()).toBe(false)
    expect(page.dialog().get('[type="submit"]').attributes('aria-disabled')).toBeUndefined()
  })

  it('is not sent on when the user goes to another page', async () => {
    const page = await sending()
    await page.router.push('/songs/8')
    await flushPromises()
    expect(page.sent.aborted).toBe(true)

    const other = await sending()
    await other.router.push('/')
    await flushPromises()
    expect(upload.uploads[1]!.aborted).toBe(true)
  })

  it.each([
    [
      problem(409, 'library_not_writable', 'ToneSmith cannot make a file in this folder.'),
      'ToneSmith cannot make a file in this folder.',
    ],
    [problem(413, 'request_too_large'), 'does not let 20 MB through at once'],
    [new Response('<h1>413</h1>', { status: 413 }), 'does not let 20 MB through at once'],
    [problem(500, 'internal_error'), 'Something went wrong on the server. Try again.'],
  ])('is refused in words, and can be sent again (%#)', async (answer, says) => {
    const page = await sending()
    await page.sent.answer(answer)

    expect(alert(page)).toContain(says)
    expect(status(page)).toBe('')
    expect(document.activeElement).toBe(page.dialog().get('[type="submit"]').element)
    expect(document.activeElement?.textContent?.trim()).toBe('Try again')
    await page.submit()
    expect(page.uploads.asked).toEqual(['start', 'stop', 'start'])
    expect(status(page)).toBe('Sending the file…')
  })

  it('says that a lost connection is tried again, and goes on where it stopped', async () => {
    const page = await sending()
    page.uploads.found = () => Promise.reject(new TypeError('no connection'))
    await page.sent.sent(50)
    await page.sent.lose()
    expect(status(page)).toBe('The connection was lost. Trying again…')
    expect(page.dialog().get('progress').attributes('value')).toBe('0.5')

    await wait(allAttempts)
    expect(alert(page)).toBe('The connection was lost. Try again to go on where it stopped.')
    expect(status(page)).toBe('')
    expect(document.activeElement?.textContent?.trim()).toBe('Try again')
    expect(page.loads()).toBe(1)

    page.uploads.found = () => page.uploads.state(3)
    await page.submit()
    expect(page.dialog().get('progress').attributes('value')).toBe('0.5')
    await upload.uploads.at(-1)!.answer(page.uploads.state(3))
    expect(upload.uploads.at(-1)!.request).toContain('offset=3')
    expect(status(page)).toBe('Sending the file…')
    expect(page.uploads.starts).toHaveLength(1)
    await upload.uploads.at(-1)!.answer(page.uploads.state(7, withFile))
    expect(page.blocks()).toEqual([expect.stringContaining('lead.gp')])
  })

  it('says that the device is offline', async () => {
    const page = await sending()
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    await page.sent.lose()

    expect(status(page)).toBe('You are offline. Sending goes on when you are back.')
  })

  it.each(['another file', 'another library'])(
    'starts anew after a lost connection when it is %s',
    async (what) => {
      const page = await sending({ add_to: [bandFolder, guitarFolder] })
      page.uploads.found = () => Promise.reject(new TypeError('no connection'))
      await page.sent.lose()
      await wait(allAttempts)
      if (what === 'another file') {
        await page.choose(new File(['made up'], 'rhythm.gp'))
        expect(page.dialog().get('[type="submit"]').text()).toBe('Add file')
      } else {
        await page.dialog().get('select').setValue('lib-1')
      }
      await page.submit()

      expect(page.uploads.starts).toHaveLength(2)
      expect(page.uploads.asked.filter((asked) => asked === 'stop')).toHaveLength(1)
      expect(page.dialog().get('progress').attributes('value')).toBe('0')
    },
  )

  it('is stopped when the dialog closes after a lost connection', async () => {
    const page = await sending()
    page.uploads.found = () => Promise.reject(new TypeError('no connection'))
    await page.sent.lose()
    await wait(allAttempts)
    await page.press('Cancel')

    expect(page.uploads.asked.at(-1)).toBe('stop')
    expect(page.messages()).toEqual([])
  })

  it.each(['Stop sending', 'Close'])(
    'may have been added when it was complete before "%s"',
    async (name) => {
      const page = await sending()
      page.uploads.stopped = () => problem(409, 'upload_finished')
      await page.press(name)

      const says = 'Sending was stopped. The file may have been added all the same'
      if (name === 'Close') {
        expect(page.messages()).toEqual([expect.stringContaining(says)])
      } else {
        expect(status(page)).toContain(says)
      }
      expect(page.loads()).toBe(2)
    },
  )

  it.each(['a piece', 'asking'])('says when the upload is gone, by %s', async (by) => {
    const page = await sending()
    const gone = () => problem(404, 'not_found', 'There is no such upload, or it has ended.')
    if (by === 'a piece') {
      await page.sent.answer(gone())
    } else {
      page.uploads.found = gone
      await page.sent.lose()
      await wait(0)
    }

    expect(alert(page)).toBe(
      'Sending took too long or the server was restarted. Add the file again.',
    )
    expect(page.messages()).toEqual([])
    await page.submit()
    expect(page.uploads.starts).toHaveLength(2)
  })

  it.each(['at once', 'after "Try again"'])(
    'may have been added when the upload is gone after all was sent, %s',
    async (when) => {
      const page = await sending()
      const gone = () => problem(404, 'not_found', 'There is no such upload, or it has ended.')
      page.uploads.found = when === 'at once' ? gone : unreachable
      await page.sent.sent(100)
      await page.sent.lose()
      await wait(allAttempts)
      if (when !== 'at once') {
        page.uploads.found = gone
        await page.submit()
      }

      expect(alert(page)).toBe(
        'Sending took too long or the server was restarted. The file may have been added all the same: look at the song before you add it again.',
      )
      expect(page.loads()).toBe(when === 'at once' ? 2 : 3)
    },
  )

  const withFile = {
    ...longRoad,
    add_to: [guitarFolder],
    entries: [entry('tab', 'lead.gp', 'download')],
  }
  // lost has sent all of a file, and got no answer.
  async function lost(reload: Answer) {
    const page = await sending({ add_to: [bandFolder, guitarFolder] })
    page.server.answer = reload
    page.uploads.found = unreachable
    await page.sent.sent(100)
    await page.sent.lose()
    await wait(allAttempts)
    expect(alert(page)).toContain('may have been added all the same')
    page.uploads.found = () => page.uploads.state(7, withFile)

    return page
  }
  const unreachable: Answer = () => Promise.reject(new TypeError('offline'))

  it('can be sent again when the page could not be loaded either, and is shown', async () => {
    const page = await lost(unreachable)
    expect(page.loads()).toBe(2)
    expect(page.dialog().findAll('option')).toHaveLength(2)
    expect(page.wrapper.get('h2').text()).toBe('Long Road')
    expect(page.wrapper.text()).not.toContain('could not be loaded')

    await page.submit()
    expect(page.blocks()).toEqual([expect.stringContaining('lead.gp')])
    expect(page.loads()).toBe(2)
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.button('Add a file').element)
  })

  it.each([
    ['fails', unreachable],
    ['has the song without it', answerWith({ add_to: [guitarFolder] })],
  ])('stays on the page when a load that began before %s', async (_, late) => {
    let release = () => {}
    const page = await lost(() => new Promise((resolve) => (release = () => resolve(late()))))
    await page.submit()
    release()
    await flushPromises()

    expect(page.blocks()).toEqual([expect.stringContaining('lead.gp')])
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('is looked for again when the dialog closes after such a load failed', async () => {
    const page = await lost(unreachable)
    page.server.answer = () => Response.json(withFile)
    await page.press('Cancel')

    expect(page.loads()).toBe(3)
    expect(page.blocks()).toEqual([expect.stringContaining('lead.gp')])
  })

  it('that is in the folder already is not offered to be sent again', async () => {
    const page = await sending()
    await page.sent.answer(problem(500, 'internal_error', 'The file is in the folder.'))

    expect(alert(page)).toBe('The file is in the folder.')
    expect(page.dialog().find('form').exists()).toBe(false)
    expect(page.dialog().find('[type="submit"]').exists()).toBe(false)
    expect(document.activeElement?.textContent?.trim()).toBe('Done')
    expect(page.loads()).toBe(2)

    await page.press('Done')
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
  })

  it('has no place when the song or the library is gone, and the page is loaded again', async () => {
    const page = await opened(answerWith({ add_to: [guitarFolder] }))
    await page.press('Add a file')
    await page.choose(lead)
    page.server.answer = answerWith()
    page.uploads.started = () => problem(404, 'not_found', 'You have no song with this ID.')
    await page.submit()

    expect(page.messages()).toEqual([expect.stringContaining('error: The file was not added')])
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.button('Add a file')).toBeUndefined()
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await sending()
    page.server.signedIn = false
    await page.sent.answer(problem(401, 'unauthenticated'))

    expect(page.router.currentRoute.value.name).toBe('sign-in')
    expect(page.messages()).toEqual(['info: Your session has ended. Sign in again.'])
  })
})

// held keeps the answer to the next change back until it is released.
function held(page: Awaited<ReturnType<typeof opened>>, answer: Answer) {
  let release = () => {}
  page.server.changed = () =>
    new Promise((resolve) => (release = () => resolve(answer() as Response)))

  return async () => {
    release()
    await flushPromises()
  }
}

const lead = (more: Partial<SongEntry> = {}) => entry('tab', 'lead.gp', 'download', more)
const gone = () => problem(404, 'not_found', 'You have no song with this ID.')

describe('the names of a song', () => {
  const correcting = async (answer = answerWith()) => {
    const page = await opened(answer)
    await page.press('Correct')

    return page
  }

  it('are corrected, and an artist can be taken away', async () => {
    const page = await correcting()
    expect(page.dialog().get('h2').text()).toBe('Correct title and artist')
    expect(page.shown()).toEqual({ title: 'Long Road', artist: 'The Placeholders' })
    expect(document.activeElement).toBe(page.wrapper.get('dialog [name="title"]').element)
    expectNewLook(page.wrapper)

    page.server.changed = answerWith({ title: 'Longer Road', artist: '' })
    await page.fill({ title: 'Longer Road', artist: '' })
    await page.submit()

    expect(page.server.sent).toEqual([
      { request: 'PATCH /api/v1/songs/7', body: { title: 'Longer Road', artist: '' } },
    ])
    expect(page.wrapper.get('h2').text()).toBe('Longer Road')
    expect(page.wrapper.text()).toContain('No artist')
    expect(page.loads()).toBe(1)
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.messages()).toEqual(['success: The song is corrected.'])
    expect(document.activeElement).toBe(page.button('Correct').element)
  })

  it('are refused when another song has them, with a way to that one', async () => {
    const page = await correcting()
    page.server.changed = () =>
      Response.json(
        {
          type: 'about:blank',
          title: 'Problem',
          status: 409,
          code: 'song_exists',
          detail: 'You have another song with this title and artist.',
          correlation_id: 'test-correlation',
          song_id: '8',
        },
        { status: 409, headers: { 'content-type': 'application/problem+json' } },
      )
    await page.fill({ title: 'Blue Door' })
    await page.submit()

    expect(page.dialog().get('[role="alert"]').text()).toBe(
      'You have another song with this title and artist.',
    )
    expect(page.shown().title).toBe('Blue Door')
    const way = page.dialog().get('a')
    expect(way.text()).toBe('Go to that song')
    expect(way.attributes('href')).toBe('/songs/8')

    await way.trigger('click')
    await flushPromises()
    expect(page.router.currentRoute.value.path).toBe('/songs/8')
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
    expect(document.activeElement?.textContent).toBe('Blue Door')
  })

  it('are refused at the field', async () => {
    const page = await correcting()
    page.server.changed = () =>
      problemWithFields([{ field: 'title', message: 'Enter a title.' }], 422, 'invalid_song')
    await page.fill({ title: '' })
    await page.submit()

    const field = page.wrapper.get('dialog [name="title"]')
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(page.dialog().text()).toContain('Enter a title.')
    expect(document.activeElement).toBe(field.element)
  })

  it('are not corrected when the song is no more', async () => {
    const page = await correcting()
    page.server.answer = gone
    page.server.changed = gone
    await page.submit()

    expect(page.messages()).toEqual(['error: You have no song with this ID.'])
    expect(page.wrapper.get('h2').text()).toBe('Song not found')
    expect(document.activeElement).toBe(page.wrapper.get('a').element)
  })

  it('leave another song alone, to which the user went meanwhile', async () => {
    const page = await correcting()
    const release = held(page, answerWith({ title: 'Longer Road' }))
    await page.submit()
    await page.router.push('/songs/8')
    await flushPromises()
    await page.press('Correct')
    await release()

    expect(page.wrapper.get('h2').text()).toBe('Blue Door')
    expect(page.shown().title).toBe('Blue Door')
    expect(page.messages()).toEqual(['success: The song is corrected.'])
  })
})

describe('what is added from the Library', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const found = (one: SongEntry): Result => ({ ...one, songs: [] })
  const choosing = async (results = [found(lead()), found(book)], song: Partial<Song> = {}) => {
    const page = await opened(answerWith(song))
    page.server.results = results
    await page.press('Add from the Library')

    return page
  }
  const rows = (page: Awaited<ReturnType<typeof opened>>) =>
    page.dialog().findAll('[data-entries] li')
  const status = (page: Awaited<ReturnType<typeof opened>>) =>
    page.dialog().get('[role="status"]').text()

  it('is looked for among everything, with one request', async () => {
    const page = await choosing()
    expect(page.dialog().get('h2').text()).toBe('Add from the Library')
    expect(page.server.searched).toEqual([{}])
    expect(rows(page).map((row) => row.get('[data-title]').text())).toEqual([
      'Long Road',
      'Forty Roads',
    ])
    // Two tabs of a song have one title.
    expect(rows(page)[0]!.text()).toContain('lead.gp')
    expect(status(page)).toBe('2 found')
    expect(document.activeElement).toBe(page.dialog().get('input[type="search"]').element)
    expectNewLook(page.wrapper)

    page.server.results = []
    await page.dialog().get('input[type="search"]').setValue('zither')
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(page.server.searched).toEqual([{}, { q: 'zither' }])
    expect(status(page)).toBe('Nothing found in the Library for “zither”.')
  })

  it('is told apart by the names of the files, too, by whoever hears it', async () => {
    const page = await choosing()
    const said = rows(page).map((row) =>
      row
        .get('button')
        .attributes('aria-describedby')!
        .split(' ')
        .map((id) => document.getElementById(id)!.textContent!.trim()),
    )

    expect(said).toEqual([['Long Road', 'lead.gp'], ['Forty Roads']])
  })

  it('is no file without an entry, and marked when the song has it', async () => {
    const page = await choosing([found(lead()), found(book), found(lead({ entry_id: null }))], {
      entries: [lead()],
    })

    expect(rows(page)).toHaveLength(2)
    expect(rows(page)[0]!.text()).toContain('Already in this song')
    expect(rows(page)[0]!.find('button').exists()).toBe(false)
    expect(rows(page)[1]!.find('button').exists()).toBe(true)
  })

  it('does not say that there is nothing when there is more', async () => {
    const page = await opened(answerWith())
    page.server.results = [found(lead({ entry_id: null }))]
    page.server.more = true
    await page.press('Add from the Library')

    expect(status(page)).toBe(
      'Only the first results are listed. Search for the title to find another.',
    )
  })

  it('goes to the song with its note', async () => {
    const page = await choosing([found(book)])
    page.server.changed = answerWith({ entries: [book] })
    await page.fill({ note: 'page 42' })
    await page.press('Add')

    expect(page.server.sent).toEqual([
      { request: 'PUT /api/v1/songs/7/entries/entry-book', body: { note: 'page 42' } },
    ])
    expect(page.blocks()).toEqual([expect.stringContaining('Note: page 42')])
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.messages()).toEqual(['success: Forty Roads is added to the song.'])
    expect(document.activeElement).toBe(page.button('Add from the Library').element)
  })

  it('needs no note', async () => {
    const page = await choosing([found(book)])
    await page.press('Add')

    // A note that the entry has by now, from another tab, stays.
    expect(page.server.sent[0]!.body).toEqual({})
  })

  it('is refused beside what was chosen, or at the note', async () => {
    const page = await choosing()
    page.server.changed = () => problem(409, 'too_many', 'This song has the most entries allowed.')
    await page.press('Add')
    expect(rows(page)[0]!.get('[role="alert"]').text()).toBe(
      'This song has the most entries allowed.',
    )
    expect(rows(page)[1]!.find('[role="alert"]').exists()).toBe(false)

    page.server.changed = () =>
      problemWithFields([{ field: 'note', message: 'The note is too long.' }], 422, 'invalid_song')
    await page.press('Add')
    expect(page.dialog().find('[role="alert"]').exists()).toBe(false)
    expect(page.dialog().text()).toContain('The note is too long.')
    expect(document.activeElement).toBe(page.dialog().get('[name="note"]').element)
  })

  it('that is no more loads the page again', async () => {
    const page = await choosing()
    page.server.changed = () => problem(404, 'not_found', 'You have no entry with this ID.')
    await page.press('Add')

    expect(page.messages()).toEqual(['error: You have no entry with this ID.'])
    expect(page.wrapper.find('dialog[open]').exists()).toBe(false)
    expect(page.loads()).toBe(2)
  })
})

describe('the note of something that a song has', () => {
  it('is added, changed and taken away', async () => {
    const page = await opened(answerWith({ entries: [lead()] }))
    await page.press('Add a note to lead.gp')
    expect(page.dialog().get('h2').text()).toBe('Add a note')
    expect(page.dialog().text()).toContain('lead.gp')
    expect(document.activeElement).toBe(page.dialog().get('[name="note"]').element)
    expectNewLook(page.wrapper)

    page.server.changed = answerWith({ entries: [lead({ note: 'capo 2' })] })
    await page.fill({ note: 'capo 2' })
    await page.submit()
    expect(page.blocks()[0]).toContain('Note: capo 2')
    expect(document.activeElement).toBe(page.button('Change note of lead.gp').element)

    await page.press('Change note of lead.gp')
    expect(page.dialog().get('h2').text()).toBe('Change note')
    expect(page.shown()).toEqual({ note: 'capo 2' })
    page.server.changed = answerWith({ entries: [lead()] })
    await page.fill({ note: '' })
    await page.submit()

    expect(page.blocks()[0]).not.toContain('Note')
    expect(page.server.sent).toEqual([
      { request: 'PUT /api/v1/songs/7/entries/entry-lead.gp', body: { note: 'capo 2' } },
      { request: 'PUT /api/v1/songs/7/entries/entry-lead.gp', body: { note: '' } },
    ])
    expect(page.messages()).toEqual([
      'success: The note is saved.',
      'success: The note is taken away.',
    ])
  })

  it('is refused at the field', async () => {
    const page = await opened(answerWith({ entries: [lead()] }))
    await page.press('Add a note to lead.gp')
    page.server.changed = () =>
      problemWithFields([{ field: 'note', message: 'The note is too long.' }], 422, 'invalid_song')
    await page.submit()

    expect(page.dialog().text()).toContain('The note is too long.')
    expect(document.activeElement).toBe(page.dialog().get('[name="note"]').element)
  })
})

describe('something that is detached', () => {
  const noted = lead({ note: 'capo 2' })
  const detached = async (after = answerWith({ missing: ['tab'] })) => {
    const page = await opened(answerWith({ entries: [noted], links: [link()] }))
    page.server.changed = after
    await page.press('Detach lead.gp')

    return page
  }
  const line = (page: Awaited<ReturnType<typeof opened>>) => page.wrapper.find('[data-detached]')

  it('goes unasked, and the page says so with the focus on Undo', async () => {
    const page = await detached()

    expect(page.server.sent).toEqual([{ request: 'DELETE /api/v1/songs/7/entries/entry-lead.gp' }])
    expect(page.blocks()).toEqual([])
    const undo = page.button('Undo')
    expect(document.activeElement).toBe(undo.element)
    const said = document.getElementById(undo.attributes('aria-describedby')!)!
    expect(said.textContent?.trim()).toBe(
      'lead.gp is detached from this song. It stays in the Library.',
    )
    expect(page.messages()).toEqual([])
    expectNewLook(page.wrapper)
  })

  it('comes back with its note', async () => {
    const page = await detached()
    page.server.changed = answerWith({ entries: [noted] })
    await page.press('Undo')

    expect(page.server.sent[1]).toEqual({
      request: 'PUT /api/v1/songs/7/entries/entry-lead.gp',
      body: { note: 'capo 2' },
    })
    expect(page.blocks()).toEqual([expect.stringContaining('Note: capo 2')])
    expect(line(page).exists()).toBe(false)
    expect(page.messages()).toEqual(['success: lead.gp is attached again.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('can be brought back until the next change or another song', async () => {
    const page = await detached(answerWith({ links: [link()] }))
    await page.press('Delete With the solo')
    expect(line(page).exists()).toBe(true)
    page.server.changed = answerWith()
    await page.press('Delete link')
    expect(line(page).exists()).toBe(false)

    const other = await detached()
    await other.router.push('/songs/8')
    await flushPromises()
    expect(line(other).exists()).toBe(false)
  })

  it('can be brought back once more after a refusal, which stands there', async () => {
    const page = await detached()
    page.server.changed = () => problem(500, 'internal_error')
    await page.press('Undo')

    expect(line(page).text()).toContain('Try again')
    expect(document.activeElement).toBe(page.button('Undo').element)
  })

  it('cannot come back when it is no more', async () => {
    const page = await detached()
    page.server.changed = () => problem(404, 'not_found', 'You have no entry with this ID.')
    await page.press('Undo')

    expect(page.messages()).toEqual(['error: You have no entry with this ID.'])
    expect(line(page).exists()).toBe(false)
    expect(page.loads()).toBe(2)
  })

  it('stays when that is refused, and says so', async () => {
    const page = await detached(() => problem(500, 'internal_error'))

    expect(page.wrapper.get('[data-thing] [role="alert"]').text()).toContain('Try again')
    expect(line(page).exists()).toBe(false)
    expect(document.activeElement).toBe(page.button('Detach lead.gp').element)
  })

  it('changes nothing on another song, to which the user went meanwhile', async () => {
    const page = await opened(answerWith({ entries: [noted] }))
    page.server.other = answerWith({ id: '8', title: 'Blue Door', entries: [noted] })
    const release = held(page, answerWith())
    await page.press('Detach lead.gp')
    await page.router.push('/songs/8')
    await flushPromises()
    expect(page.button('Detach lead.gp').attributes('aria-disabled')).toBeUndefined()
    await release()

    expect(page.wrapper.get('h2').text()).toBe('Blue Door')
    expect(page.blocks()).toHaveLength(1)
    expect(line(page).exists()).toBe(false)
    expect(page.messages()).toEqual(['success: lead.gp is detached from its song.'])
  })

  it('is told by a toast after the user left for another page', async () => {
    const page = await opened(answerWith({ entries: [noted] }))
    const release = held(page, answerWith())
    await page.press('Detach lead.gp')
    await page.router.push('/library')
    await release()

    expect(page.messages()).toEqual(['success: lead.gp is detached from its song.'])
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened(answerWith({ entries: [noted] }))
    page.server.signedIn = false
    page.server.changed = () => problem(401, 'unauthenticated')
    await page.press('Detach lead.gp')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('a song that is deleted', () => {
  const done = () => new Response(null, { status: 204 })
  const asked = async (more: Partial<Song> = {}) => {
    const page = await opened(answerWith(more))
    await page.press('Delete song')

    return page
  }
  const confirm = (page: Awaited<ReturnType<typeof opened>>) =>
    page.wrapper.get('dialog[open] [data-action="confirm"]').trigger('click').then(flushPromises)

  it('goes after a question that says what goes and what stays', async () => {
    const page = await asked({
      entries: [lead(), book],
      links: [link(), link({ id: 'link-2', name: 'Another' })],
    })
    const question = page.dialog().text()
    expect(question).toContain('Delete Long Road?')
    expect(question).toContain('Its 2 links and 1 note are deleted, too.')
    expect(question).toContain('All files stay in their folders and in the Library')
    expect(question).toContain('does not come back by itself')
    expect(page.server.sent).toEqual([])

    page.server.changed = done
    await confirm(page)

    expect(page.server.sent).toEqual([{ request: 'DELETE /api/v1/songs/7' }])
    expect(page.router.currentRoute.value.name).toBe('home')
    expect(page.messages()).toEqual(['success: Long Road is deleted.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
    expect(document.activeElement?.textContent).toBe('Songs')
  })

  it.each([
    [{}, ''],
    [{ links: [link()] }, 'Its 1 link is deleted, too.'],
    [{ entries: [book, { ...lead(), note: 'capo 2' }] }, 'Its 2 notes are deleted, too.'],
  ])('is asked about with what it has: %o', async (more, says) => {
    const page = await asked(more)

    expect(/Its .*? too\./.exec(page.dialog().text())?.[0] ?? '').toBe(says)
  })

  it('stays when that is refused, and the page says so', async () => {
    const page = await asked()
    page.server.changed = () => problem(500, 'internal_error')
    await confirm(page)

    expect(page.wrapper.get('[role="alert"]').text()).toContain('Try again')
    expect(document.activeElement).toBe(page.button('Delete song').element)
  })

  it('is gone already for a user who deleted it elsewhere', async () => {
    const page = await asked()
    page.server.answer = gone
    page.server.changed = gone
    await confirm(page)

    expect(page.messages()).toEqual(['error: You have no song with this ID.'])
    expect(page.wrapper.get('h2').text()).toBe('Song not found')
  })

  it.each([
    ['done', done, 'success: Long Road is deleted.'],
    [
      'refused',
      () => problem(500, 'internal_error'),
      'error: Deleting Long Road failed. Something went wrong on the server. Try again.',
    ],
  ])('leaves the user on the song they went to meanwhile, when %s', async (_, answer, says) => {
    const page = await asked()
    const release = held(page, answer)
    await confirm(page)
    await page.router.push('/songs/8')
    await flushPromises()
    await release()

    expect(page.router.currentRoute.value.path).toBe('/songs/8')
    expect(page.wrapper.get('h2').text()).toBe('Blue Door')
    expect(page.messages()).toEqual([says])
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
  })
})

describe('the page of a song', () => {
  it('says that a song has no artist, and that a library cannot be reached', async () => {
    const { wrapper } = await opened(
      answerWith({ artist: '', unreachable_libraries: [{ name: 'Guitar', last_read_at: null }] }),
    )

    expect(wrapper.text()).toContain('No artist')
    expect(wrapper.get('[data-unreachable]').text()).toContain(
      'The library Guitar cannot be reached',
    )
  })

  it.each([
    [404, 'not_found'],
    [400, 'invalid_request'],
  ])('says that there is no song at the address (%i)', async (status, code) => {
    const { wrapper } = await opened(() => problem(status, code))

    expect(wrapper.get('h2').text()).toBe('Song not found')
    expect(wrapper.get('a').attributes('href')).toBe('/')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('offers another try after a failure, and gives the focus to the title', async () => {
    const { wrapper, server } = await opened(() => problem(500, 'internal_error'))
    expect(wrapper.get('[role="alert"]').text()).toBe('The song could not be loaded.')

    server.answer = answerWith()
    const retry = wrapper.get<HTMLElement>('[data-action="retry"]')
    retry.element.focus()
    await retry.trigger('click')
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it('shows another song when the address changes, without what played', async () => {
    const { wrapper, router } = await opened(
      answerWith({ entries: [entry('track', 'slow.mp3', 'audio')] }),
    )
    await wrapper.get('button[aria-label="Play slow.mp3"]').trigger('click')

    await router.push('/songs/8')
    await flushPromises()

    expect(wrapper.get('h2').text()).toBe('Blue Door')
    expect(wrapper.find('audio').exists()).toBe(false)
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const { router, server, wrapper } = await opened(answerWith())
    server.signedIn = false
    server.other = () => problem(401, 'unauthenticated')

    await router.push('/songs/8')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(wrapper.text()).not.toContain('could not be loaded')
  })
})
