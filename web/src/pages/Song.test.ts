import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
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

// The page of a song: everything that it has (004/FR-011), what it does not have, with the search sites there
// (004/FR-012), and links that the user adds, changes and deletes (004/FR-013) and that open outside of ToneSmith
// (004/FR-014).

type Song = components['schemas']['Song']
type SongEntry = components['schemas']['SongEntry']
type SongLink = components['schemas']['SongLink']
type Site = components['schemas']['SearchSite']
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
    // What the server answers to a change of a link, and what it was sent.
    changed: answerWith(),
    sent: [] as { request: string; body?: unknown }[],
    other: answerWith({ id: '8', title: 'Blue Door', artist: '' }),
    signedIn: true,
  }
  const change = async (request: Request) => {
    const text = await request.text()
    server.sent.push({
      request: `${request.method} ${new URL(request.url).pathname}`,
      ...(text ? { body: JSON.parse(text) } : {}),
    })

    return server.changed()
  }
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => (server.signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/songs/7': () => server.answer(),
    'GET /api/v1/songs/8': () => server.other(),
    'GET /api/v1/me/search-sites': () => server.sites(),
    'POST /api/v1/songs/7/links': change,
    'PATCH /api/v1/songs/7/links/link-1': change,
    'DELETE /api/v1/songs/7/links/link-1': change,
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
    button,
    async press(name: string) {
      const found = button(name)
      found.element.focus()
      await found.trigger('click')
      await flushPromises()
    },
    async fill(values: { url?: string; kind?: string; name?: string }) {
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
      fetch.mock.calls.filter(([{ url }]) => new URL(url).pathname === '/api/v1/songs/7').length,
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
beforeEach(() => {
  media = installMediaStub()
})

enableAutoUnmount(afterEach)

afterEach(() => {
  media.restore()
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

  it('are refused at the field, and what was typed stays', async () => {
    const page = await opened(answerWith())
    await page.press('Add a link')
    page.server.changed = () =>
      problemWithFields([{ field: 'url', message: 'Enter an address.' }], 422, 'invalid_link')
    await page.fill({ url: 'javascript:alert(1)' })
    await page.submit()

    const field = page.wrapper.get('[name="url"]')
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(page.wrapper.get('dialog').text()).toContain('Enter an address.')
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
