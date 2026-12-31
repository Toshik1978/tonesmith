import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import type { components } from '../api/schema'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import { installMediaStub } from '../testing/mediaStub'
import { expectNewLook } from '../testing/newLook'

// The page of a song: everything that it has (004/FR-011), what it does not have (004/FR-012), and links that open
// outside of ToneSmith (004/FR-014).

type Song = components['schemas']['Song']
type SongEntry = components['schemas']['SongEntry']
type SongLink = components['schemas']['SongLink']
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

async function opened(answer: Answer) {
  const server = {
    answer,
    other: answerWith({ id: '8', title: 'Blue Door', artist: '' }),
    signedIn: true,
  }
  const { client } = stubApi({
    'GET /api/v1/me': () => (server.signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/songs/7': () => server.answer(),
    'GET /api/v1/songs/8': () => server.other(),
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
        [toastsKey as symbol]: createToasts(),
      },
    },
  })
  await flushPromises()

  return {
    wrapper,
    router,
    server,
    // blocks are the things that the song has, as text; headings those of the parts.
    blocks: () => wrapper.findAll('[data-thing]').map((block) => block.text()),
    headings: () => wrapper.findAll('h3').map((heading) => heading.text()),
    missing: () => wrapper.findAll('[data-missing]').map((outline) => outline.text()),
  }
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
  it('is said for each kind, without a button', async () => {
    const { wrapper, headings, missing } = await opened(
      answerWith({ missing: ['tab', 'track', 'lesson'] }),
    )

    expect(headings()).toEqual(['What is missing'])
    expect(missing()).toEqual([
      expect.stringMatching(/^Tab\s*You have no tab for this song\.$/),
      expect.stringMatching(/^Track\s*You have no track for this song\.$/),
      expect.stringMatching(/^Lesson\s*You have no lesson for this song\. .*video, book or course/),
    ])
    expect(wrapper.findAll('button, a')).toHaveLength(0)
    expectNewLook(wrapper)
  })

  it('is not mentioned when nothing is missing', async () => {
    const { headings } = await opened(
      answerWith({ entries: [entry('tab', 'lead.gp', 'download')] }),
    )

    expect(headings()).toEqual(['What you have'])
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
