import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, problemWithFields, stubApi } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { expectNewLook } from '../../testing/newLook'

// What an administrator does to libraries: choose a folder and connect it for a user, see the state, have it read,
// rename and disconnect it (003/FR-001, 003/FR-002, 003/FR-005, 003/FR-006), and share
// it with everyone once they confirm the right to (003/FR-026). A library of Calibre is connected with a tag (003/FR-004).

type Library = components['schemas']['AdminLibrary']
type Responder = (request: Request) => Response | Promise<Response>

const ada = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10' // the administrator of meResponse
const grace = '7d0f6c1e-8a53-4f0e-9f5a-0a4f2f1c9b01'

const user = (id: string, display_name: string, email: string) => ({
  id,
  display_name,
  email,
  status: 'active',
  is_admin: id === ada,
  has_authenticator: false,
  sign_in_methods: ['password'],
  created_at: '2026-01-02T03:04:05Z',
  reset_link_expires_at: null,
})
const users = [
  user(grace, 'Grace User', 'grace@example.com'),
  user(ada, 'Ada Admin', 'admin@example.com'),
]

const guitar: Library = {
  id: '11111111-1111-4111-8111-111111111111',
  owner_id: grace,
  shared_by: null,
  shared_at: null,
  name: 'Guitar',
  path: '/srv/music/grace',
  tag: null,
  accepts_files: false,
  state: 'ready',
  last_read_at: '2026-12-01T10:00:00Z',
  files: 1234,
  unreadable_files: 5,
}

// The administrator's own one, and the same shared by them.
const own: Library = { ...guitar, owner_id: ada }
const shared: Library = {
  ...guitar,
  owner_id: null,
  shared_by: ada,
  shared_at: '2026-12-02T10:00:00Z',
}

// The administrator's library of Calibre, and the tags of its books.
const calibre: Library = { ...own, tag: 'Guitar' }
const tags = [
  { name: 'Guitar', books: 12 },
  { name: 'Theory', books: 1 },
]

// The folders of the server, by the folder they are in; '' is the top.
const tree: Record<string, string[]> = {
  '': ['/srv/music'],
  '/srv/music': ['ada', 'grace'],
  '/srv/music/ada': ['Books'],
  '/srv/music/ada/Books': [],
}

const noContent = () => new Response(null, { status: 204 })

async function opened(options: { libraries?: Library[]; routes?: Record<string, Responder> } = {}) {
  let libraries = options.libraries ?? [guitar]
  const toasts = createToasts()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => meResponse(),
    'GET /api/v1/me/settings': () => Response.json([]),
    'GET /api/v1/admin/users': () => Response.json({ users, invites: [] }),
    'GET /api/v1/admin/libraries': () => Response.json(libraries),
    'GET /api/v1/admin/library-folders': (request) => {
      const parent = new URL(request.url).searchParams.get('parent') ?? ''

      return Response.json(
        tree[parent]!.map((name) => ({
          name,
          path: parent ? `${parent}/${name}` : name,
          calibre: name === 'grace',
        })),
      )
    },
    'GET /api/v1/admin/library-tags': () => Response.json(tags),
    'POST /api/v1/admin/libraries': async (request) => {
      const body = (await request.clone().json()) as Partial<Library>
      const added: Library = {
        ...guitar,
        ...body,
        id: '33333333-3333-4333-8333-333333333333',
        accepts_files: false,
        state: 'new',
        last_read_at: null,
        files: 0,
        unreadable_files: 0,
      }
      libraries = [...libraries, added]

      return Response.json(added, { status: 201 })
    },
    [`PATCH /api/v1/admin/libraries/${guitar.id}`]: async (request) => {
      const body = (await request.clone().json()) as { name: string }
      libraries = libraries.map((item) => (item.id === guitar.id ? { ...item, ...body } : item))

      return noContent()
    },
    [`DELETE /api/v1/admin/libraries/${guitar.id}`]: () => {
      libraries = libraries.filter((item) => item.id !== guitar.id)

      return noContent()
    },
    [`POST /api/v1/admin/libraries/${guitar.id}/read`]: () => {
      libraries = libraries.map((item) => ({ ...item, state: 'reading' }))

      return noContent()
    },
    ...options.routes,
  })
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/admin/libraries')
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
  const messages = () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`)

  return { wrapper, router, fetch, messages }
}

type Page = Awaited<ReturnType<typeof opened>>
type Wrapper = Page['wrapper']

const sent = (fetch: Page['fetch']) =>
  fetch.mock.calls.map(([r]) => r).filter((r) => r.method !== 'GET')
const card = (wrapper: Wrapper, name: string) =>
  wrapper.findAll('li').find((item) => item.find('h4').exists() && item.get('h4').text() === name)!
const dialog = (wrapper: Wrapper) => wrapper.get('dialog[open]:not([role="alertdialog"])')
const question = (wrapper: Wrapper) => wrapper.get('dialog[open][role="alertdialog"]')
const folders = (wrapper: Wrapper) =>
  dialog(wrapper)
    .findAll('li span[id]')
    .map((name) => name.text())
const focused = () => document.activeElement?.textContent?.trim()

async function press(scope: { findAll: Wrapper['findAll'] }, label: string) {
  const button = scope.findAll('button').find((candidate) => candidate.text() === label)
  if (!button) {
    throw new Error(`no button "${label}"`)
  }
  ;(button.element as HTMLElement).focus()
  await button.trigger('click')
  await flushPromises()
}

const pressAt = (wrapper: Wrapper, folder: string, label: string) =>
  press(
    dialog(wrapper)
      .findAll('li')
      .find((row) => row.get('span[id]').text() === folder)!,
    label,
  )

async function save(wrapper: Wrapper) {
  dialog(wrapper).get<HTMLButtonElement>('button[type="submit"]').element.focus()
  await dialog(wrapper).get('form').trigger('submit')
  await flushPromises()
}

// chosen opens the dialog and chooses the folder /srv/music/ada, or else grace, which holds a Calibre library.
async function chosen(options: Parameters<typeof opened>[0] = {}, folder = 'ada') {
  const page = await opened(options)
  await press(page.wrapper, 'Connect a folder')
  await pressAt(page.wrapper, '/srv/music', 'Open')
  await pressAt(page.wrapper, folder, 'Choose')

  return page
}

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

describe('the libraries page', () => {
  it('shows of each library whose it is, its state, its last good reading and its counts', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('nav').text()).toContain('Libraries')
    expect(wrapper.get('h3').text()).toBe('Libraries')
    const text = card(wrapper, 'Guitar').text()
    for (const fact of ['Grace User (grace@example.com)', '/srv/music/grace', 'Ready']) {
      expect(text).toContain(fact)
    }
    expect(card(wrapper, 'Guitar').get('time').attributes('datetime')).toBe(guitar.last_read_at)
    const facts = card(wrapper, 'Guitar')
      .findAll('dd')
      .map((fact) => fact.text())
    expect(facts.slice(-2)).toEqual([new Intl.NumberFormat().format(1234), '5'])
    expect(card(wrapper, 'Guitar').text()).toContain(
      'may have no right to read them, or they are damaged or locked.',
    )
    expectNewLook(wrapper)

    const whole = await opened({ libraries: [{ ...guitar, unreadable_files: 0 }] })
    expect(card(whole.wrapper, 'Guitar').text()).not.toContain('no right')
  })

  it.each([
    ['new', 'Waiting to be read'],
    ['reading', 'Being read'],
    ['failed', 'The last reading failed'],
  ] as const)('says of a library that is %s: %s', async (state, words) => {
    const { wrapper } = await opened({ libraries: [{ ...guitar, state, last_read_at: null }] })

    expect(card(wrapper, 'Guitar').text()).toContain(words)
    expect(card(wrapper, 'Guitar').text()).toContain('None yet')
  })

  it('shows the last good reading of a folder that cannot be reached', async () => {
    const { wrapper } = await opened({ libraries: [{ ...guitar, state: 'unreachable' }] })

    expect(card(wrapper, 'Guitar').text()).toContain('Not reachable')
    expect(card(wrapper, 'Guitar').text()).toContain('What was found in it is kept.')
    expect(card(wrapper, 'Guitar').get('time').attributes('datetime')).toBe(guitar.last_read_at)
  })

  it('shows of a shared library who confirmed the right to share it and when', async () => {
    const { wrapper } = await opened({ libraries: [shared] })
    const text = card(wrapper, 'Guitar').text()

    expect(text).toContain('Who sees itEveryone on this instance')
    expect(text).toMatch(/Shared by\s*Ada Admin \(admin@example\.com\), who confirmed the right to/)
    expect(card(wrapper, 'Guitar').get('time').attributes('datetime')).toBe(shared.shared_at)

    const gone = await opened({ libraries: [{ ...shared, shared_by: null }] })
    expect(card(gone.wrapper, 'Guitar').text()).toMatch(/Shared by\s*Deleted user, who confirmed/)

    const ofOne = await opened()
    expect(card(ofOne.wrapper, 'Guitar').text()).not.toContain('Shared by')
  })

  it('says so when there is none, and only once that is known', async () => {
    const { wrapper } = await opened({ libraries: [] })
    expect(wrapper.text()).toContain('No library yet')

    const loading = await opened({
      routes: { 'GET /api/v1/admin/libraries': () => new Promise<Response>(() => {}) },
    })
    expect(loading.wrapper.text()).not.toContain('No library yet')
  })

  it('offers another try when they cannot be loaded, and none against a refusal', async () => {
    let failing = true
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/libraries': () =>
          failing ? problem(500, 'internal_error') : Response.json([guitar]),
      },
    })
    expect(wrapper.get('[role="alert"]').text()).toBe('The libraries could not be loaded.')

    failing = false
    await press(wrapper, 'Try again')
    expect(card(wrapper, 'Guitar').exists()).toBe(true)

    const refused = await opened({
      routes: {
        'GET /api/v1/admin/libraries': () => problem(403, 'forbidden', 'For administrators only.'),
      },
    })
    expect(refused.wrapper.get('[role="alert"]').text()).toBe('For administrators only.')
    expect(refused.wrapper.find('[data-action="retry"]').exists()).toBe(false)
  })

  it('loads the list again on Refresh', async () => {
    let files = 1
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/libraries': () => Response.json([{ ...guitar, files: files++ }]),
      },
    })

    await press(wrapper, 'Refresh')

    expect(card(wrapper, 'Guitar').text()).toContain('Files2')
    expect(focused()).toBe('Refresh')
  })
})

describe('the libraries page, connecting', () => {
  it('goes through the folders level by level, and up again', async () => {
    const { wrapper } = await opened()
    await press(wrapper, 'Connect a folder')
    expect(folders(wrapper)).toEqual(['/srv/music'])

    await pressAt(wrapper, '/srv/music', 'Open')
    expect(folders(wrapper)).toEqual(['ada', 'grace'])
    expect(focused()).toBe('Folders in /srv/music')

    await pressAt(wrapper, 'ada', 'Open')
    await pressAt(wrapper, 'Books', 'Open')
    expect(dialog(wrapper).text()).toContain('There is no folder in here that can be connected.')

    await press(dialog(wrapper), 'Up one level')
    await press(dialog(wrapper), 'Up one level')
    expect(folders(wrapper)).toEqual(['ada', 'grace'])
    await press(dialog(wrapper), 'Up one level')
    expect(folders(wrapper)).toEqual(['/srv/music'])
    expect(focused()).toBe('Folders open to ToneSmith')
  })

  it('names the setting that opens folders when there is none', async () => {
    const { wrapper } = await opened({
      routes: { 'GET /api/v1/admin/library-folders': () => Response.json([]) },
    })
    await press(wrapper, 'Connect a folder')

    expect(dialog(wrapper).get('[data-no-roots]').text()).toContain('TONESMITH_LIBRARY_ROOTS')
  })

  it('says why a folder cannot be opened, and stays where it is', async () => {
    const reason = 'ToneSmith has no right to read this folder.'
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/admin/library-folders': (request) =>
          new URL(request.url).searchParams.has('parent')
            ? problem(422, 'folder_unreadable', reason)
            : Response.json([{ name: '/srv/music', path: '/srv/music', calibre: false }]),
      },
    })
    await press(wrapper, 'Connect a folder')
    await pressAt(wrapper, '/srv/music', 'Open')

    expect(dialog(wrapper).get('[role="alert"]').text()).toBe(reason)
    expect(folders(wrapper)).toEqual(['/srv/music'])
    expect(focused()).toBe('Open')
  })

  it('connects the chosen folder, for the administrator unless they choose another user', async () => {
    const { wrapper, fetch, messages } = await chosen()
    const name = dialog(wrapper).get<HTMLInputElement>('input[name="name"]')
    const owner = dialog(wrapper).get<HTMLSelectElement>('select[name="owner"]')
    expect(dialog(wrapper).get('[data-folder]').text()).toBe('/srv/music/ada')
    expect(name.element.value).toBe('ada')
    expect(document.activeElement).toBe(name.element)
    expect(owner.element.value).toBe(ada)
    expectNewLook(wrapper)

    await name.setValue('Lessons')
    await owner.setValue(grace)
    await save(wrapper)

    expect(await sent(fetch)[0]!.json()).toEqual({
      name: 'Lessons',
      owner_id: grace,
      path: '/srv/music/ada',
    })
    expect(wrapper.find('dialog[open]').exists()).toBe(false)
    expect(card(wrapper, 'Lessons').text()).toContain('Waiting to be read')
    expect(messages()[0]).toContain('success: The folder is connected.')
  })

  it('goes back to the folders where they were left', async () => {
    const { wrapper } = await chosen()

    await press(dialog(wrapper), 'Choose another folder')

    expect(folders(wrapper)).toEqual(['ada', 'grace'])
    expect(focused()).toBe('Folders in /srv/music')
  })

  it('lists the folders anew for another choice, without one that was taken meanwhile', async () => {
    let taken = false
    const { wrapper } = await chosen({
      routes: {
        'GET /api/v1/admin/library-folders': (request) => {
          const parent = new URL(request.url).searchParams.get('parent')
          const names = parent
            ? tree[parent]!.filter((name) => !taken || name !== 'ada')
            : tree['']!

          return Response.json(
            names.map((name) => ({
              name,
              path: parent ? `${parent}/${name}` : name,
              calibre: false,
            })),
          )
        },
        'POST /api/v1/admin/libraries': () => {
          taken = true

          return problem(409, 'folder_taken', 'This folder is connected already.')
        },
      },
    })
    await save(wrapper)

    await press(dialog(wrapper), 'Choose another folder')

    expect(folders(wrapper)).toEqual(['grace'])
    expect(focused()).toBe('Folders in /srv/music')
  })

  it('says why the folder is refused, and at the name why that is', async () => {
    const taken = 'This folder is connected already.'
    const { wrapper } = await chosen({
      routes: { 'POST /api/v1/admin/libraries': () => problem(409, 'folder_taken', taken) },
    })
    await save(wrapper)
    expect(dialog(wrapper).get('form [role="alert"]').text()).toBe(taken)

    const refuse = (field: string, message: string) =>
      chosen({
        routes: {
          'POST /api/v1/admin/libraries': () =>
            problemWithFields([{ field, message }], 422, 'invalid_library'),
        },
      })
    const gone = await refuse('path', 'This folder is not there.')
    await save(gone.wrapper)
    expect(dialog(gone.wrapper).get('form [role="alert"]').text()).toBe('This folder is not there.')

    const named = await refuse('name', 'Enter a name.')
    await save(named.wrapper)
    const input = dialog(named.wrapper).get('input[name="name"]')
    expect(input.attributes('aria-invalid')).toBe('true')
    expect(dialog(named.wrapper).text()).toContain('Enter a name.')
    expect(document.activeElement).toBe(input.element)
  })

  it('connects a folder for everyone only once the right to share it is confirmed', async () => {
    const { wrapper, fetch } = await chosen()
    await dialog(wrapper).get('select[name="owner"]').setValue('everyone')
    await save(wrapper)
    expect(question(wrapper).text()).toContain('Share ada with everyone?')
    expect(question(wrapper).text()).toContain('open and download everything in it')
    expect(question(wrapper).text()).not.toContain('correction')
    expect(question(wrapper).text()).not.toContain('Files you removed')
    await press(question(wrapper), 'Cancel')
    expect(sent(fetch)).toEqual([])
    expect(wrapper.find('dialog[open]:not([role="alertdialog"])').exists()).toBe(true)

    await save(wrapper)
    await question(wrapper).get('input[type="checkbox"]').setValue(true)
    await press(question(wrapper), 'Share with everyone')

    expect(await sent(fetch)[0]!.json()).toEqual({
      name: 'ada',
      owner_id: null,
      path: '/srv/music/ada',
      confirm_right_to_share: true,
    })
    expect(wrapper.find('dialog[open]').exists()).toBe(false)
    expect(card(wrapper, 'ada').text()).toContain('Everyone on this instance')
  })

  it('asks for a name before the question whether to share', async () => {
    const { wrapper, fetch } = await chosen()
    await dialog(wrapper).get('select[name="owner"]').setValue('everyone')
    await dialog(wrapper).get('input[name="name"]').setValue('  ')
    await save(wrapper)

    expect(wrapper.find('dialog[open][role="alertdialog"]').exists()).toBe(false)
    expect(sent(fetch)).toEqual([])
    expect(dialog(wrapper).text()).toContain('Enter a name.')
    expect((document.activeElement as HTMLInputElement).name).toBe('name')
  })

  it('says a refusal in a toast when the dialog was closed meanwhile', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, messages } = await chosen({
      routes: {
        'POST /api/v1/admin/libraries': () => new Promise<Response>((done) => (answer = done)),
      },
    })
    await save(wrapper)
    await press(dialog(wrapper), 'Cancel')
    answer(problem(409, 'folder_taken', 'This folder is connected already.'))
    await flushPromises()

    expect(messages()).toEqual([
      'error: Connecting the folder failed. This folder is connected already.',
    ])
  })
})

describe('the libraries page, changing', () => {
  it('renames a library, without offering another folder or user', async () => {
    const { wrapper, fetch, messages } = await opened()
    await press(card(wrapper, 'Guitar'), 'Rename')
    expect(dialog(wrapper).find('select').exists()).toBe(false)
    expect(dialog(wrapper).text()).not.toContain('folder')

    await dialog(wrapper).get('input[name="name"]').setValue('Lessons')
    await save(wrapper)

    expect(await sent(fetch)[0]!.json()).toEqual({ name: 'Lessons' })
    expect(card(wrapper, 'Lessons').exists()).toBe(true)
    expect(messages()).toEqual(['success: The library is renamed.'])
  })

  it('shares a library only once its warning is read and the right confirmed', async () => {
    const { wrapper, fetch, messages } = await opened({ libraries: [own] })
    await press(card(wrapper, 'Guitar'), 'Share with everyone')
    const box = () => question(wrapper).get<HTMLInputElement>('input[type="checkbox"]')

    for (const words of [
      'Share Guitar with everyone?',
      'Every user of this instance will be able to open and download everything in it.',
      'You are responsible for having the right to share it. ToneSmith does not check that.',
      'Every correction',
      'sorted by hand',
      'Files you removed since the last reading are still listed by name.',
      'If you removed any, read the library again first.',
      'I have the right to share everything in it',
    ]) {
      expect(question(wrapper).text()).toContain(words)
    }
    expect(box().element.checked).toBe(false)
    await press(question(wrapper), 'Share with everyone')
    expect(wrapper.find('dialog[open][role="alertdialog"]').exists()).toBe(true)
    expect(sent(fetch)).toEqual([])

    // What was ticked before the answer was no is not ticked the next time.
    await box().setValue(true)
    await press(question(wrapper), 'Cancel')
    await press(card(wrapper, 'Guitar'), 'Share with everyone')
    expect(box().element.checked).toBe(false)

    await box().setValue(true)
    await press(question(wrapper), 'Share with everyone')

    expect(await sent(fetch)[0]!.json()).toEqual({ owner_id: null, confirm_right_to_share: true })
    expect(card(wrapper, 'Guitar').text()).toContain('Everyone on this instance')
    expect(messages()).toEqual(['success: Guitar is shared with everyone.'])
    expect(focused()).toBe('Stop sharing')
    expectNewLook(wrapper)
  })

  it('gives a shared library to one user, the administrator unless they choose another', async () => {
    const { wrapper, fetch, messages } = await opened({ libraries: [shared] })
    await press(card(wrapper, 'Guitar'), 'Stop sharing')
    const user = question(wrapper).get<HTMLSelectElement>('select')
    expect(question(wrapper).text()).toContain('Stop sharing Guitar?')
    expect(question(wrapper).text()).toContain('Every correction')
    expect(user.element.value).toBe(ada)

    await user.setValue(grace)
    await press(question(wrapper), 'Stop sharing')

    expect(await sent(fetch)[0]!.json()).toEqual({ owner_id: grace })
    expect(card(wrapper, 'Guitar').text()).toContain('Grace User (grace@example.com)')
    expect(messages()).toEqual(['success: Guitar is no longer shared.'])
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('does not offer to share the library of another user, and says why', async () => {
    const { wrapper } = await opened()

    expect(card(wrapper, 'Guitar').text()).not.toContain('Share with everyone')
    expect(card(wrapper, 'Guitar').text()).toContain('belongs to another user')

    const mine = await opened({ libraries: [own] })
    expect(card(mine.wrapper, 'Guitar').text()).not.toContain('belongs to another user')
  })

  it('says at the library why it cannot be shared', async () => {
    const { wrapper } = await opened({
      libraries: [own],
      routes: {
        [`PATCH /api/v1/admin/libraries/${guitar.id}`]: () =>
          problem(403, 'library_of_other_user', 'This library belongs to another user.'),
      },
    })
    await press(card(wrapper, 'Guitar'), 'Share with everyone')
    await question(wrapper).get('input[type="checkbox"]').setValue(true)
    await press(question(wrapper), 'Share with everyone')

    expect(card(wrapper, 'Guitar').get('[role="alert"]').text()).toBe(
      'This library belongs to another user.',
    )
    expect(focused()).toBe('Share with everyone')
  })

  it('has a library read, and shows its state anew', async () => {
    const { wrapper, messages } = await opened()

    await press(card(wrapper, 'Guitar'), 'Read now')

    expect(card(wrapper, 'Guitar').text()).toContain('Being read')
    expect(messages()[0]).toContain('success: A reading of Guitar is asked for.')
    expect(focused()).toBe('Read now')
  })

  it('warns before it disconnects, and does nothing when the answer is no', async () => {
    const { wrapper, fetch, messages } = await opened()
    await press(card(wrapper, 'Guitar'), 'Disconnect')
    expect(question(wrapper).text()).toContain('Disconnect Guitar?')
    expect(question(wrapper).text()).toContain('entries are removed, with every correction')
    expect(question(wrapper).text()).toContain('files in the folder stay as they are')
    expect(focused()).toBe('Cancel')
    await press(question(wrapper), 'Cancel')
    expect(sent(fetch)).toEqual([])

    await press(card(wrapper, 'Guitar'), 'Disconnect')
    await press(question(wrapper), 'Disconnect')

    expect(wrapper.text()).toContain('No library yet')
    expect(messages()).toEqual(['success: Guitar is disconnected.'])
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('says at the library why an action failed, and in a toast when it is gone', async () => {
    let gone = false
    const { wrapper, messages } = await opened({
      routes: {
        'GET /api/v1/admin/libraries': () => Response.json(gone ? [] : [guitar]),
        [`POST /api/v1/admin/libraries/${guitar.id}/read`]: () => problem(500, 'internal_error'),
        [`PATCH /api/v1/admin/libraries/${guitar.id}`]: () => {
          gone = true

          return problem(404, 'not_found', 'No library has this ID.')
        },
      },
    })
    await press(card(wrapper, 'Guitar'), 'Read now')
    expect(card(wrapper, 'Guitar').get('[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )

    await press(card(wrapper, 'Guitar'), 'Rename')
    await save(wrapper)
    expect(wrapper.find('dialog[open]').exists()).toBe(false)
    expect(messages()).toEqual(['error: No library has this ID.'])
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })
})

// 004/FR-017
describe('the libraries page, adding files', () => {
  const patch = `PATCH /api/v1/admin/libraries/${guitar.id}`

  it('allows it for the folder of any user once it is said what happens, and ends it', async () => {
    const { wrapper, fetch, messages } = await opened()
    expect(card(wrapper, 'Guitar').text()).toContain('Adding filesNot allowed')

    await press(card(wrapper, 'Guitar'), 'Allow adding files')
    expect(focused()).toBe('Cancel')
    for (const words of [
      'Allow adding files to Guitar?',
      'ToneSmith will make new files and folders in this folder.',
      'It never changes or deletes one that is there.',
      'Only Grace User (grace@example.com) can add files.',
    ]) {
      expect(question(wrapper).text()).toContain(words)
    }
    expectNewLook(wrapper)
    await press(question(wrapper), 'Cancel')
    expect(sent(fetch)).toEqual([])

    await press(card(wrapper, 'Guitar'), 'Allow adding files')
    await press(question(wrapper), 'Allow adding files')
    expect(await sent(fetch)[0]!.json()).toEqual({ accepts_files: true })
    expect(card(wrapper, 'Guitar').text()).toContain('Adding filesAllowed')
    expect(focused()).toBe('Stop adding files')

    await press(card(wrapper, 'Guitar'), 'Stop adding files')
    expect(await sent(fetch)[1]!.json()).toEqual({ accepts_files: false })
    expect(card(wrapper, 'Guitar').text()).toContain('Adding filesNot allowed')
    expect(focused()).toBe('Allow adding files')
    expect(messages()).toEqual([
      'success: Files can be added to Guitar.',
      'success: Files can no longer be added to Guitar. Those that were added stay.',
    ])
  })

  it.each([
    ['shared', shared],
    ['of Calibre', calibre],
  ])('does not offer it for a library that is %s', async (_, library) => {
    const { wrapper } = await opened({ libraries: [library] })

    expect(card(wrapper, 'Guitar').text()).not.toMatch(/adding files/i)
  })

  it('says at the library what to do when no file can be made there', async () => {
    const reason = 'ToneSmith cannot make a file in this folder.'
    const { wrapper } = await opened({
      routes: { [patch]: () => problem(409, 'library_not_writable', reason) },
    })
    await press(card(wrapper, 'Guitar'), 'Allow adding files')
    await press(question(wrapper), 'Allow adding files')

    expect(card(wrapper, 'Guitar').get('[role="alert"]').text()).toBe(reason)
    expect(card(wrapper, 'Guitar').text()).toContain('Adding filesNot allowed')
    expect(focused()).toBe('Allow adding files')
  })
})

describe('the libraries page, Calibre', () => {
  const tag = (scope: ReturnType<typeof dialog>) =>
    scope.get<HTMLSelectElement>('select[name="tag"]')
  const tagsAsked = (fetch: Page['fetch']) =>
    fetch.mock.calls
      .map(([request]) => new URL(request.url))
      .filter((url) => url.pathname.endsWith('/library-tags'))
      .map((url) => url.searchParams.get('path'))

  it('says which folder holds a Calibre library, and connects it with a tag', async () => {
    const { wrapper, fetch } = await opened()
    await press(wrapper, 'Connect a folder')
    await pressAt(wrapper, '/srv/music', 'Open')
    const rows = dialog(wrapper)
      .findAll('li')
      .map((row) => row.text().includes('Calibre library'))
    expect(rows).toEqual([false, true])

    await pressAt(wrapper, 'grace', 'Choose')
    expect(tagsAsked(fetch)).toEqual(['/srv/music/grace'])
    const offered = tag(dialog(wrapper)).findAll('option')
    expect(offered.map((option) => option.text())).toEqual([
      'Choose a tag',
      'Guitar (12 books)',
      'Theory (1 book)',
    ])
    expectNewLook(wrapper)

    await save(wrapper)
    expect(sent(fetch)).toEqual([])
    expect(tag(dialog(wrapper)).attributes('aria-invalid')).toBe('true')
    expect(dialog(wrapper).text()).toContain('Choose a tag of the books to take.')
    expect(document.activeElement).toBe(tag(dialog(wrapper)).element)

    await tag(dialog(wrapper)).setValue('Theory')
    await save(wrapper)
    expect(await sent(fetch)[0]!.json()).toEqual({
      name: 'grace',
      owner_id: ada,
      path: '/srv/music/grace',
      tag: 'Theory',
    })
    expect(card(wrapper, 'grace').text()).toContain('TagTheory')
  })

  it('asks for no tag of a plain folder', async () => {
    const { wrapper, fetch } = await chosen()

    expect(dialog(wrapper).find('select[name="tag"]').exists()).toBe(false)
    expect(tagsAsked(fetch)).toEqual([])
  })

  it('asks for the tag before the question whether to share', async () => {
    const { wrapper } = await chosen({}, 'grace')
    await dialog(wrapper).get('select[name="owner"]').setValue('everyone')
    await save(wrapper)

    expect(wrapper.find('dialog[open][role="alertdialog"]').exists()).toBe(false)
    expect(document.activeElement).toBe(tag(dialog(wrapper)).element)
  })

  it('says why a library without a tag cannot be connected, and looks again', async () => {
    let listed: typeof tags = []
    const { wrapper, fetch } = await chosen(
      { routes: { 'GET /api/v1/admin/library-tags': () => Response.json(listed) } },
      'grace',
    )
    expect(dialog(wrapper).text()).toContain('No book in this Calibre library has a tag')
    await save(wrapper)
    expect(sent(fetch)).toEqual([])

    listed = tags
    await press(dialog(wrapper), 'Try again')
    expect(tag(dialog(wrapper)).findAll('option')).toHaveLength(3)
  })

  it('says why the tags cannot be listed, and tries again', async () => {
    const reason = 'The Calibre library cannot be read. Close Calibre and try again.'
    let isFree = false
    const { wrapper } = await chosen(
      {
        routes: {
          'GET /api/v1/admin/library-tags': () =>
            isFree ? Response.json(tags) : problem(422, 'calibre_unreadable', reason),
        },
      },
      'grace',
    )
    expect(dialog(wrapper).get('[data-load-failure]').text()).toContain(reason)

    isFree = true
    await press(dialog(wrapper), 'Try again')
    expect(tag(dialog(wrapper)).element.value).toBe('')
  })

  it('says that a tag is needed while the tags still load', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, fetch } = await chosen(
      {
        routes: {
          'GET /api/v1/admin/library-tags': () =>
            new Promise<Response>((resolve) => (answer = resolve)),
        },
      },
      'grace',
    )
    expect(dialog(wrapper).find('[role="alert"]').exists()).toBe(false)

    await save(wrapper)
    expect(sent(fetch)).toEqual([])
    expect(dialog(wrapper).get('[role="alert"]').text()).toBe('Choose a tag of the books to take.')

    answer(Response.json(tags))
    await flushPromises()
    expect(tag(dialog(wrapper)).attributes('aria-invalid')).toBe('true')
    expect(dialog(wrapper).text()).toContain('Choose a tag of the books to take.')
  })

  it('says at the tag why it is refused', async () => {
    const { wrapper } = await chosen(
      {
        routes: {
          'POST /api/v1/admin/libraries': () =>
            problemWithFields(
              [{ field: 'tag', message: 'Choose another.' }],
              422,
              'invalid_library',
            ),
        },
      },
      'grace',
    )
    await tag(dialog(wrapper)).setValue('Guitar')
    await save(wrapper)

    expect(dialog(wrapper).text()).toContain('Choose another.')
    expect(document.activeElement).toBe(tag(dialog(wrapper)).element)
  })

  it('changes the tag, also of another user, once it is said what goes', async () => {
    const { wrapper, fetch, messages } = await opened({
      libraries: [{ ...calibre, owner_id: grace }],
    })
    expect(card(wrapper, 'Guitar').text()).toContain('TagGuitar')
    await press(card(wrapper, 'Guitar'), 'Change tag')
    expect(tagsAsked(fetch)).toEqual([guitar.path])
    expect(question(wrapper).text()).toContain('without the new tag')
    expect(question(wrapper).text()).toContain('every correction')
    expect(tag(question(wrapper)).element.value).toBe('Guitar')

    // The tag that it has is no change.
    await press(question(wrapper), 'Change tag')
    expect(sent(fetch)).toEqual([])

    await tag(question(wrapper)).setValue('Theory')
    await press(question(wrapper), 'Change tag')
    expect(await sent(fetch)[0]!.json()).toEqual({ tag: 'Theory' })
    expect(card(wrapper, 'Guitar').text()).toContain('TagTheory')
    expect(messages()[0]).toContain('success: The tag of Guitar is changed.')
    expect(focused()).toBe('Change tag')
  })

  it('offers no tag for a plain folder', async () => {
    const { wrapper } = await opened()

    expect(card(wrapper, 'Guitar').text()).not.toContain('Change tag')
  })

  it('says what helps when Calibre could not be read', async () => {
    const { wrapper } = await opened({ libraries: [{ ...calibre, state: 'unreachable' }] })
    expect(card(wrapper, 'Guitar').text()).toContain('Calibre is writing to it')

    const failed = await opened({ libraries: [{ ...calibre, state: 'failed' }] })
    expect(card(failed.wrapper, 'Guitar').text()).toContain('open the library once in Calibre')

    const renamed = await opened({ libraries: [{ ...calibre, state: 'no_tagged_books' }] })
    expect(card(renamed.wrapper, 'Guitar').text()).toContain('StateNo book has the tag')
    expect(card(renamed.wrapper, 'Guitar').text()).toContain('Everything that was found is kept')
    expect(card(renamed.wrapper, 'Guitar').text()).toContain(
      'choose the new name with “Change tag”',
    )

    const plain = await opened({ libraries: [{ ...own, state: 'unreachable' }] })
    expect(card(plain.wrapper, 'Guitar').text()).not.toContain('Calibre')
  })
})
