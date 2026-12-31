import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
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

// Looking into a folder and sorting what is in it (003/FR-015, 003/FR-016).

type Item = components['schemas']['LibraryFolderItem']

const library = '00000000-0000-4000-8000-00000000000a'
const nothing = { tab: 0, track: 0, video: 0, document: 0, ebook: 0, other: 0 }

const folder = (path: string, more: Partial<Item> = {}): Item => ({
  path,
  is_folder: true,
  files: { ...nothing, tab: 2 },
  counts_as: 'single',
  in_parts: false,
  decided: 'Tabs',
  made: [],
  ...more,
})
const file = (path: string, more: Partial<Item> = {}): Item =>
  folder(path, { is_folder: false, files: { ...nothing, tab: 1 }, ...more })

const bands = folder('Tabs/Bands', { files: { ...nothing, tab: 1200, track: 1 } })
const riff = file('Tabs/riff.gp')

// opened opens the page of a folder. The server has these folders, and gives two items at a time.
async function opened(
  folders: Record<string, Item[]>,
  path = 'Tabs',
  shared = false,
  self: Partial<Item> = {},
) {
  const server = {
    folders,
    // self is what the opened folder counts as.
    self: { counts_as: 'single', in_parts: false, decided: 'Tabs', made: [], ...self },
    // refuses answers in place of the server.
    refuses: null as null | (() => Response | Promise<Response>),
    signedIn: true,
  }
  const asked: Record<string, string>[] = []
  const sent: Record<string, string>[] = []
  const { client } = stubApi({
    'GET /api/v1/me': () => (server.signedIn ? meResponse() : problem(401, 'unauthenticated')),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/library/folder': (request) => {
      const query = Object.fromEntries(new URL(request.url).searchParams)
      asked.push(query)
      if (server.refuses) {
        return server.refuses()
      }
      const items = server.folders[query.path!]
      if (!items) {
        return problem(404, 'not_found', 'There is no such folder or file.')
      }
      const from = Number(query.cursor ?? 0)

      return Response.json({
        library: 'Guitar',
        shared,
        ...server.self,
        items: items.slice(from, from + 2),
        next_cursor: from + 2 < items.length ? String(from + 2) : null,
      })
    },
    'GET /api/v1/library/unsorted': () =>
      Response.json({ items: [], next_cursor: null, total: 7, libraries: 1 }),
    'GET /api/v1/library/placements': () => Response.json({ placements: [], next_cursor: null }),
    'GET /api/v1/library/song-preview': () =>
      Response.json({
        songs: 2,
        artists: 1,
        without_artist: 0,
        examples: [],
        artist_as_title: 'Ann Example',
      }),
    'PUT /api/v1/library/placements': async (request) => {
      const body = (await request.clone().json()) as Record<string, string>
      sent.push(body)
      server.folders.Tabs = server.folders.Tabs!.map((item) =>
        item.path === body.path
          ? { ...item, counts_as: body.choice as Item['counts_as'], decided: item.path }
          : item,
      )

      return Response.json({
        ...body,
        library: 'Guitar',
        shared,
        is_folder: true,
        entry: null,
        automatic: false,
      })
    },
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  const toasts = createToasts()
  const unsorted = createUnsorted()
  await router.push({ name: 'library-folder', query: { library, path } })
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
  const controls = (name: string) =>
    wrapper.findAll('a, button').filter((one) => one.text() === name)

  return {
    wrapper,
    router,
    server,
    asked,
    sent,
    unsorted,
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
    text: () => plain(wrapper.text()),
    status: () => wrapper.get('[data-listed]').text(),
    // rows are the texts of each row, apart.
    rows: () =>
      wrapper.findAll('[data-items] > li').map((row) =>
        row
          .findAll('[data-name], p, button, a')
          .map((part) => plain(part.text()))
          .join(' | '),
      ),
    self: () => plain(wrapper.get('[data-self]').text()),
    above: () =>
      wrapper
        .get('nav[aria-label="Folders above"]')
        .findAll('a')
        .map((link) => [link.text(), link.attributes('href')]),
    dialog: () => wrapper.find('dialog[open]:not([role])'),
    control: (name: string, index = 0) => controls(name)[index]!,
    async press(name: string, index = 0) {
      const control = controls(name)[index]!
      ;(control.element as HTMLElement).focus()
      await control.trigger('click')
      await flushPromises()
    },
  }
}

enableAutoUnmount(afterEach)
afterEach(() => {
  document.body.innerHTML = ''
})

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

const addressOf = (path: string) => `/library/folder?library=${library}&path=${path}`

describe('a folder', () => {
  it('lists what is directly in it, with what each part counts as', async () => {
    const page = await opened({ Tabs: [bands, riff] })

    expect(page.wrapper.get('h2').text()).toBe('Tabs')
    expect(page.rows()).toEqual([
      `Bands | ${(1200).toLocaleString()} tabs, 1 track | Single entries, as the folder Tabs | Sort | Open`,
      'riff.gp | 1 tab | Single entry, as the folder Tabs | Sort',
    ])
    expect(page.status()).toBe('2 folders and files.')
    expect(page.text()).toContain('Library Guitar')
    expect(page.wrapper.get('[data-library] bdi').text()).toBe('Guitar')
    expect(page.asked).toEqual([{ library_id: library, path: 'Tabs' }])
    for (const [name, index] of [
      ['Sort', 1],
      ['Open', 0],
    ] as const) {
      const described = page.control(name, index).attributes('aria-describedby')!
      expect(document.getElementById(described)!.textContent).toBe('Bands')
    }
    expectNewLook(page.wrapper)
  })

  it.each([
    [folder('Tabs/A', { counts_as: 'waiting', decided: '' }), 'Waits to be sorted'],
    [folder('Tabs/A', { counts_as: 'book', decided: 'Tabs/A' }), 'Book'],
    [folder('Tabs/A', { counts_as: 'course', decided: 'Tabs/A' }), 'Course'],
    [folder('Tabs/A', { counts_as: 'entry', decided: 'Tabs/A' }), 'Belongs to a book or course'],
    [folder('Tabs/A', { counts_as: 'single', decided: '' }), 'Single entries'],
    [folder('Tabs/A', { counts_as: 'songs', decided: 'Tabs/A' }), 'Songs by artist'],
    [folder('Tabs/A', { counts_as: 'song', decided: 'Tabs/A' }), 'One song'],
    [folder('Tabs/A', { counts_as: 'left_out', decided: 'Tabs/A' }), 'Left out'],
    [folder('Tabs/A', { in_parts: true, decided: 'Tabs/A' }), 'Single entries Sorted in parts'],
    [folder('Tabs/A', { counts_as: undefined, in_parts: true, decided: '' }), 'Sorted in parts'],
    [
      folder('Tabs/A', { counts_as: 'songs', in_parts: true, decided: 'Old/Bands' }),
      'Songs by artist, as the folder Bands Sorted in parts',
    ],
    [
      file('Tabs/a.zip', { files: { ...nothing, other: 1 }, decided: '' }),
      'Found by its name only',
    ],
  ])('says of %o: %s', async (item, said) => {
    const page = await opened({ Tabs: [item] })

    expect(page.rows()[0]!.split(' | ')[2]).toBe(said)
    expect(page.status()).toBe('1 folder or file.')
  })

  it('has its path as links to the folders above, which end at To sort', async () => {
    const page = await opened({ 'Tabs/Bands/Ann': [riff] }, 'Tabs/Bands/Ann')

    expect(page.above()).toEqual([
      ['To sort', '/library/to-sort'],
      ['Tabs', addressOf('Tabs')],
      ['Bands', addressOf('Tabs/Bands')],
    ])
    expect(page.control('What was decided').attributes('href')).toBe('/library/to-sort#decided')
  })

  it.each([
    [{ in_parts: true }, 'Single entries Sorted in parts'],
    [{ counts_as: 'songs', decided: 'Old/Bands' }, 'Songs by artist, as the folder Bands'],
    [{ counts_as: 'course', decided: '' }, 'Course'],
    [{ counts_as: undefined, in_parts: true, decided: '' }, 'Sorted in parts'],
  ] as [Partial<Item>, string][])('says what it counts as itself: %o', async (self, said) => {
    const page = await opened({ Tabs: [riff] }, 'Tabs', false, self)

    expect(page.self()).toBe(said)
  })

  it('has nothing to say of itself when that is so', async () => {
    const page = await opened({ Books: [bands] }, 'Books', false, {
      counts_as: undefined,
      decided: '',
    })

    expect(page.wrapper.find('[data-self]').exists()).toBe(false)
  })

  it.each([
    'Tabs #1 & 50% + more?',
    '<b>Tabs',
    'a=b;c %2F ',
    'Tabs \u202egnp.sbat\u202c \u05d0\u05d1',
  ])('has any name in its address and as text: %s', async (name) => {
    const inner = `${name}/${name}`
    const page = await opened({ [name]: [folder(inner, { decided: name })], [inner]: [riff] }, name)
    expect(page.wrapper.get('h2').element.textContent).toBe(name)
    expect(page.wrapper.get('[data-name]').element.textContent).toBe(name)
    // Kept apart, so that it does not turn the text around it.
    expect(page.wrapper.get('[data-name]').element.tagName).toBe('BDI')

    const address = page.control('Open').attributes('href')!
    await page.router.push(address)
    await flushPromises()

    expect(page.asked.at(-1)!.path).toBe(inner)
    expect(page.rows()).toHaveLength(1)
    expect(page.wrapper.find('b').exists()).toBe(false)
  })

  it('opens a folder in it, gives the focus to its name, and goes back', async () => {
    const page = await opened({ Tabs: [bands], 'Tabs/Bands': [folder('Tabs/Bands/Ann'), riff] })
    await page.press('Open')

    expect(page.wrapper.get('h2').text()).toBe('Bands')
    expect(page.rows()).toHaveLength(2)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)

    page.router.back()
    await flushPromises()
    await flushPromises()

    expect(page.wrapper.get('h2').text()).toBe('Tabs')
    expect(page.rows()).toHaveLength(1)
  })

  it('shows nothing of the folder before while another one loads', async () => {
    const page = await opened({ Tabs: [bands] })
    let answer: (response: Response) => void = () => {}
    page.server.refuses = () => new Promise((resolve) => (answer = resolve))
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    await page.press('Open')
    await vi.advanceTimersByTimeAsync(100)
    vi.useRealTimers()

    expect(page.rows()).toEqual([])
    expect(page.text()).toContain('Loading the folder…')
    answer(problem(500, 'internal_error'))
    await flushPromises()
    expect(page.text()).toContain('The folder could not be loaded.')
  })

  it('comes with "Show more", which gives the focus to the first new item', async () => {
    const page = await opened({ Tabs: [bands, riff, file('Tabs/solo.gp')] })
    expect(page.status()).toBe('The first 2 folders and files are listed.')
    await page.press('Show more')

    expect(page.rows()).toHaveLength(3)
    expect(document.activeElement).toBe(page.wrapper.findAll('[data-items] > li')[2]!.element)
  })

  it('that could not be loaded is asked for again', async () => {
    const page = await opened({ Tabs: [bands] })
    page.server.refuses = () => problem(500, 'internal_error')
    await page.router.push(addressOf('Tabs/Bands'))
    await flushPromises()
    expect(page.text()).toContain('The folder could not be loaded.')
    page.server.refuses = null
    page.server.folders['Tabs/Bands'] = [riff]
    await page.press('Try again')

    expect(page.rows()).toHaveLength(1)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('says when all files in it are missing', async () => {
    const page = await opened({ Tabs: [] })

    expect(page.wrapper.get('h3').text()).toBe('Nothing in this folder')
    expect(page.text()).toContain('missing')
  })

  it.each(['Gone', ''])('that is no more, or none, says so: "%s"', async (path) => {
    const page = await opened({}, path)

    expect(page.wrapper.get('h3').text()).toBe('Folder not found')
    expect(page.above()[0]).toEqual(['To sort', '/library/to-sort'])
    expect(page.asked).toHaveLength(path ? 1 : 0)
    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('that the user does not sort says why', async () => {
    const page = await opened({ Tabs: [bands] })
    page.server.refuses = () => problem(403, 'forbidden', 'Only an administrator can sort it.')
    await page.router.push(addressOf('Tabs/Bands'))
    await flushPromises()

    expect(page.wrapper.get('h3').text()).toBe('You cannot sort this folder')
    expect(page.text()).toContain('Only an administrator can sort it.')
  })

  it('leads to the sign-in page when the session has ended', async () => {
    const page = await opened({ Tabs: [bands] })
    page.server.signedIn = false
    page.server.refuses = () => problem(401, 'unauthenticated')
    await page.press('Open')

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })

  it('is marked where everyone sees it', async () => {
    const page = await opened({ Tabs: [bands] }, 'Tabs', true)
    expect(page.wrapper.findAll('[data-shared]')).toHaveLength(1)
    await page.press('Sort', 1)

    expect(page.dialog().text()).toContain('Everyone sees this change.')
  })
})

describe('sorting what is in a folder', () => {
  it('loads the list anew, with the focus on the heading', async () => {
    const page = await opened({ Tabs: [bands, riff] })
    await page.press('Sort', 1)
    expect(page.dialog().text()).toContain('Sort Bands')
    await page.dialog().get('input[value="songs"]').setValue()
    await page.dialog().get('form').trigger('submit')
    await flushPromises()

    expect(page.sent).toEqual([{ library_id: library, path: 'Tabs/Bands', choice: 'songs' }])
    expect(page.dialog().exists()).toBe(false)
    expect(page.rows()[0]).toContain('| Songs by artist |')
    expect(page.messages()).toEqual(['success: Bands is sorted as songs by artist.'])
    expect(page.unsorted.total.value).toBe(7)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)

    // It can be said again.
    await page.press('Sort', 1)
    expect(page.dialog().text()).toContain('Sort Bands')
  })

  it('is there for the folder itself', async () => {
    const page = await opened({ Tabs: [riff] })
    const described = page.control('Sort').attributes('aria-describedby')!
    expect(document.getElementById(described)!.textContent!.trim()).toBe('Tabs')
    await page.press('Sort')
    expect(page.dialog().text()).toContain('Sort Tabs')
    await page.dialog().get('input[value="songs"]').setValue()
    page.server.self.counts_as = 'songs'
    await page.dialog().get('form').trigger('submit')
    await flushPromises()

    expect(page.sent).toEqual([{ library_id: library, path: 'Tabs', choice: 'songs' }])
    expect(page.self()).toBe('Songs by artist')
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('is not there for a folder without files', async () => {
    const page = await opened({ Tabs: [] })

    expect(page.control('Sort')).toBeUndefined()
  })

  // Another decision that says the same would make a new entry, without what was corrected.
  it.each([
    [
      'a book of the layout',
      folder('Tabs/A', { counts_as: 'book', decided: '', made: ['book'] }),
      'book',
    ],
    ['a file that is found by itself', riff, 'single'],
  ])('does not offer what the part is already: %s', async (_, item, left) => {
    const page = await opened({ Tabs: [item] })
    await page.press('Sort', 1)

    const offered = page.dialog().findAll('input[type="radio"]')
    expect(offered.length).toBeGreaterThan(1)
    expect(offered.map((radio) => radio.attributes('value'))).not.toContain(left)
  })

  it.each([
    ['itself', 0],
    ['of a row', 1],
  ])('offers a new book for a folder that waits: %s', async (_, index) => {
    const waits = { counts_as: 'waiting', decided: '' } as const
    const page = await opened({ New: [folder('New/Method', waits)] }, 'New', false, waits)
    await page.press('Sort', index)

    expect(page.dialog().find('input[value="book"]').exists()).toBe(true)
  })

  it('does not offer what the folder is already', async () => {
    const page = await opened({ Tabs: [riff] }, 'Tabs', false, {
      counts_as: 'course',
      decided: '',
      made: ['course', 'book'],
    })
    await page.press('Sort')

    const offered = page.dialog().findAll('input[type="radio"]')
    expect(offered.map((radio) => radio.attributes('value'))).toEqual([
      'songs',
      'song',
      'entry',
      'single',
      'left_out',
    ])
  })

  it('only closes the dialog when its question leads to the page that is open', async () => {
    const page = await opened({ Tabs: [bands] })
    await page.press('Sort')
    await page.dialog().get('input[value="songs"]').setValue()
    await flushPromises()
    await page.press('Open Tabs')

    expect(page.dialog().exists()).toBe(false)
    expect(page.router.currentRoute.value.fullPath).toBe(addressOf('Tabs'))
    expect(page.asked).toHaveLength(1)
    expect(document.activeElement).toBe(page.control('Sort').element)
  })

  it('closes the dialog when the user goes to another folder', async () => {
    const page = await opened({ Tabs: [bands], 'Tabs/Bands': [riff] })
    await page.press('Sort', 1)
    await page.router.push(addressOf('Tabs/Bands'))
    await flushPromises()

    expect(page.dialog().exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })
})
