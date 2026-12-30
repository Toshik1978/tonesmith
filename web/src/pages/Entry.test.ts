import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import type { components } from '../api/schema'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { installMediaStub } from '../testing/mediaStub'
import { expectNewLook } from '../testing/newLook'

// The page of an entry: how a book is read, what came with it, and what its user can change (US2 of
// specs/003-library/spec.md, 003/FR-017 and 003/FR-030).

type Entry = components['schemas']['LibraryEntry']
type File = components['schemas']['LibraryEntryFile']
type Folder = components['schemas']['LibraryEntryFolder']

const id = '00000000-0000-4000-8000-000000000001'
const otherId = '00000000-0000-4000-8000-000000000002'

const book: Entry = {
  id,
  kind: 'book',
  title: 'Guitar Care at Home',
  person: 'Jane Example',
  description: '',
  guessed: false,
  shared: false,
  by_hand: false,
  paper: false,
  own_paper: false,
  folders: [],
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
  reads_book: false,
  opens_as: 'audio',
  ...more,
})

const folder = (path: string, files: File[], library = 'Guitar'): Folder => ({
  library,
  path,
  files,
})

const pdf = file('Guitar Care.pdf', { kind: 'document', reads_book: true, opens_as: 'pdf' })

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
    signedIn: true,
  }
  const sent: unknown[] = []
  const toasts = createToasts()
  const { client } = stubApi({
    'GET /api/v1/me': () =>
      server.signedIn ? meResponse({ is_admin: isAdmin }) : problem(401, 'unauthenticated'),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/library/entries': () => Response.json({ results: [], has_libraries: true }),
    'GET /api/v1/library/entries/no-id': () => problem(400, 'invalid_request'),
    [`GET /api/v1/library/entries/${id}`]: () => server.answer(),
    [`GET /api/v1/library/entries/${otherId}`]: () => server.other(),
    [`PATCH /api/v1/library/entries/${id}`]: async (request) => {
      sent.push(await request.clone().json())

      return server.change()
    },
    [`DELETE /api/v1/library/entries/${id}`]: () => {
      sent.push('delete')

      return server.remove()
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

  return {
    wrapper,
    router,
    server,
    sent,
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
    expect(page.text()).toContain('Guessed from the name · Shared with everyone')
    const description = page.wrapper.get('[data-description]')
    expect(description.element.textContent).toBe('First line\nSecond line')
    expect(description.classes()).toContain('whitespace-pre-line')
    expectNewLook(page.wrapper)
  })

  it('leaves out what is not known', async () => {
    const page = await opened(answerWith({ ...book, person: '' }))

    expect(page.wrapper.find('[data-description]').exists()).toBe(false)
    expect(page.text()).not.toContain('Guessed')
    expect(page.text()).not.toContain('Shared')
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

    expect(page.wrapper.findAll('h3').map((title) => title.text())).toEqual(['Files'])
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
            file('02.mp3', { missing: true, size: 34_567 }),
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
        file('02.mp3', { missing: true }),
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
    expect(page.sent).toEqual([])

    await confirm(page)

    expect(page.sent).toEqual(['delete'])
    expect(page.router.currentRoute.value.fullPath).toBe('/library')
    expect(page.messages()).toEqual(['success: Kitchen Table Chords is deleted.'])
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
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
    ['found in a library', { by_hand: false }, false],
    ['shared, to who is no administrator', { shared: true }, false],
    ['shared, to an administrator', { shared: true }, true],
  ])('alone can be changed and deleted: %s', async (_, more, offered) => {
    const page = await opened(answerWith({ ...byHand, ...more }), { isAdmin: offered })

    expect(page.button('Change') !== undefined).toBe(offered)
    expect(page.button('Delete') !== undefined).toBe(offered)
  })
})
