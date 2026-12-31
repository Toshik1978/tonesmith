import { expect, test, type Locator, type Page, type Route } from '@playwright/test'

// Where the keyboard focus is after an action was answered, accepted or refused (001/FR-055). Only a real browser
// shows it: jsdom leaves the focus on a control that a browser would take it from. The pages are the real ones of the
// service, and their API is answered here, so that a request can be held while the focus is looked at and each refusal
// can be had without bringing the service into the state that causes it. Nothing reaches the database.

type Answer = { status?: number; json?: unknown }
type Responder = () => Answer

const problem = (status: number, code: string, field?: [string, string]): Answer => ({
  status,
  json: {
    type: 'about:blank',
    title: 'Problem',
    status,
    code,
    detail: 'The action was refused.',
    correlation_id: 'e2e',
    ...(field ? { errors: [{ field: field[0], message: field[1] }] } : {}),
  },
})
const broken = () => problem(500, 'internal')
const done = () => ({ status: 204 })

const me = {
  id: '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10',
  email: 'admin@example.com',
  display_name: 'Ada Admin',
  is_admin: true,
  has_password: true,
  has_authenticator: false,
  has_passkey: false,
  can_sign_in_again: true,
  created_at: '2026-01-02T03:04:05Z',
}
const invite = {
  id: '7d0f6c1e-8a53-4f0e-9f5a-0a4f2f1c9b01',
  email: 'invited@example.com',
  created_at: '2026-01-02T03:04:05Z',
  expires_at: '2036-01-02T03:04:05Z',
}
const issued = () => ({
  status: 201,
  json: {
    id: invite.id,
    url: 'https://tones.example.com/link#made-up',
    expires_at: invite.expires_at,
  },
})
const provider = {
  id: '3b1c9d52-6a0e-4a3c-8f5e-5d2a7c4e8f10',
  slug: 'example',
  display_name: 'Example SSO',
  issuer: 'https://sso.example.com',
  client_id: 'tonesmith',
  scopes: ['openid'],
  enabled: true,
  client_secret_set: true,
  redirect_uri: 'https://tones.example.com/auth/oidc/example/callback',
}
const library = {
  id: '9a6f1f0c-51f0-4a3b-8a6e-2f7f3c0d4b11',
  owner_id: me.id,
  shared_by: null,
  shared_at: null,
  name: 'Guitar',
  path: '/srv/music',
  state: 'ready',
  last_read_at: '2026-01-02T03:04:05Z',
  files: 3,
  unreadable_files: 0,
}
const renameLibrary = `PATCH /api/v1/admin/libraries/${library.id}`
const item = {
  library_id: library.id,
  library: library.name,
  shared: false,
  path: 'Discs of 2009',
  is_folder: true,
  files: { tab: 0, track: 12, video: 0, document: 0, ebook: 0, other: 0 },
  names: ['01 Intro.mp3'],
}
const read = { kind: 'book', title: 'gc_home', person: '', description: '' }
const entry = {
  ...read,
  id: '5e0d1f7a-2b64-4c9e-9a51-6c1c0e7f2d33',
  read,
  corrected: [],
  songs: [],
  guessed: true,
  shared: false,
  by_hand: false,
  paper: false,
  own_paper: false,
  folders: [
    {
      library_id: library.id,
      library: library.name,
      path_in_library: 'Old/Disc',
      path: 'Old/Disc',
      files: [],
      places: [
        {
          path: 'Old/Disc',
          file_kind: null,
          makes_entry: false,
          decision: { path: 'Old/Disc' },
        },
      ],
    },
  ],
}
const searchSites = '/api/v1/me/search-sites'
const saveSites = `PUT ${searchSites}`
const sites = ['Tab Shelf', 'Riff Barn', 'Wide Web'].map((name) => ({
  name,
  url: 'https://example.com/search?q={query}',
}))
const song = {
  id: '6f2b1c3d-7a41-4d0e-8c55-1b9e0d3f4a66',
  title: 'Long Road',
  artist: 'The Placeholders',
  entries: [],
  links: [],
  missing: [],
  add_to: [],
  unreachable_libraries: [],
}
const songPage = `/songs/${song.id}`
const addSong = 'POST /api/v1/songs'
const addFile = `POST /api/v1/songs/${song.id}/files`
const upload = {
  id: '8c3d5e7f-1a2b-4c3d-9e4f-5a6b7c8d9e0f',
  size: 7,
  received: 0,
  part_bytes: 20_000_000,
}
// added answers the start of an upload and its only part, after which song is as added says.
const added = (as: object = song): Record<string, Responder> => ({
  [addFile]: () => ({ status: 201, json: upload }),
  [`POST /api/v1/song-uploads/${upload.id}/parts`]: () => ({
    json: { ...upload, received: upload.size, song: as },
  }),
})
const addTo = [{ id: library.id, name: library.name }]
const addLink = `POST /api/v1/songs/${song.id}/links`
const correctSong = `PATCH /api/v1/songs/${song.id}`
const deleteSong = `DELETE /api/v1/songs/${song.id}`
const attached = {
  entry_id: entry.id,
  kind: 'tab',
  title: song.title,
  person: song.artist,
  guessed: false,
  shared: false,
  missing: false,
  reason: null,
  file: null,
  single_file: null,
  file_name: 'lead.gp',
  tuning: '',
  note: '',
  automatic: false,
}
const attach = `PUT /api/v1/songs/${song.id}/entries/${entry.id}`
const detach = `DELETE /api/v1/songs/${song.id}/entries/${entry.id}`
const withEntry = {
  [`GET /api/v1/songs/${song.id}`]: () => ({ json: { ...song, entries: [attached] } }),
}
const entryPage = `/library/entries/${entry.id}`
// The same entry as a tab, which can become a song, and the songs to which it can be added.
const asTab = {
  [`GET /api/v1/library/entries/${entry.id}`]: () => ({
    json: { ...entry, kind: 'tab', title: song.title, person: song.artist },
  }),
  'GET /api/v1/songs': () => ({ json: { songs: [song], next_cursor: null, add_to: [] } }),
}
const addToSong = `Add to ${song.title}, ${song.artist}`
const placements = '/api/v1/library/placements'
const decide = `PUT ${placements}`
const undo = `DELETE ${placements}`
const change = `PATCH /api/v1/library/entries/${entry.id}`
const addBook = 'POST /api/v1/library/entries'
const saveProvider = `PUT /api/v1/admin/identity-providers/${provider.id}`

// open answers the requests of the page at path, and opens it. A request that routes does not name is answered like a
// server that fails, so the page does not show what a test waits for.
async function open(page: Page, path: string, routes: Record<string, Responder> = {}) {
  const answers: Record<string, Responder> = {
    'GET /api/v1/me': () => ({ json: me }),
    'GET /api/v1/version': () => ({ json: { version: '1.2.3', commit: 'abc', built_at: '' } }),
    'GET /api/v1/auth/options': () => ({
      json: { password_sign_in: true, passkeys: false, providers: [] },
    }),
    'GET /api/v1/admin/users': () => ({ json: { users: [], invites: [invite] } }),
    'GET /api/v1/admin/identity-providers': () => ({ json: [provider] }),
    'GET /api/v1/admin/libraries': () => ({ json: [library] }),
    'GET /api/v1/library/unsorted': () => ({
      json: { items: [item], next_cursor: null, total: 1, libraries: 1 },
    }),
    [`GET ${placements}`]: () => ({
      json: {
        placements: [
          {
            library_id: library.id,
            library: library.name,
            path: 'Old',
            choice: 'left_out',
            entry: null,
          },
        ],
        next_cursor: null,
      },
    }),
    [`GET /api/v1/library/entries/${entry.id}`]: () => ({ json: entry }),
    [`GET ${searchSites}`]: () => ({ json: { sites } }),
    'GET /api/v1/songs': () => ({ json: { songs: [], next_cursor: null, add_to: [] } }),
    'GET /api/v1/songs/recent': () => ({ json: { songs: [] } }),
    [`GET /api/v1/songs/${song.id}`]: () => ({ json: song }),
    ...routes,
  }
  const received: string[] = []
  const held = new Map<string, Promise<void>>()

  await page.route('**/api/v1/**', async (route: Route) => {
    const key = `${route.request().method()} ${new URL(route.request().url()).pathname}`
    received.push(key)
    await held.get(key)
    const answer = (answers[key] ?? broken)()
    await route.fulfill({
      status: answer.status ?? 200,
      ...(answer.json === undefined
        ? { body: '' }
        : {
            contentType:
              (answer.status ?? 200) < 400 ? 'application/json' : 'application/problem+json',
            body: JSON.stringify(answer.json),
          }),
    })
  })
  await page.goto(path)

  return {
    count: (key: string) => received.filter((one) => one === key).length,
    // hold keeps the answer to key back until the function it returns is called.
    hold(key: string) {
      let release = () => {}
      held.set(key, new Promise((resolve) => (release = resolve)))

      return () => release()
    },
  }
}

const signedOut = { 'GET /api/v1/me': () => problem(401, 'unauthenticated') }
const openLink = (purpose: 'invite' | 'reset') => ({
  ...signedOut,
  'POST /api/v1/links/inspect': () => ({
    json: { id: invite.id, purpose, email: invite.email, expires_at: invite.expires_at },
  }),
})

const named = (name: string) => (page: Page) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const editProvider = (page: Page) => named('Edit')(page).click()
const startBook = (page: Page) => named('Add a paper book')(page).click()
const startSorting = async (page: Page) => {
  await named('Sort')(page).click()
  await page.getByRole('radio', { name: 'A new book' }).check()
}
const startChange = async (page: Page) => {
  await named('Change')(page).click()
  await page.getByRole('textbox', { name: 'Title' }).fill('Guitar Care at Home')
}
const startSite = (page: Page) => named('Add a site')(page).click()
const startSong = (page: Page) => named('New song')(page).click()
const startFile = async (page: Page) => {
  await named('Add a file')(page).click()
  await page
    .locator('input[type="file"]')
    .setInputFiles({ name: 'Long Road.pdf', mimeType: '', buffer: Buffer.from('made up') })
}
// On the start page a file needs the names of its song.
const startNamedFile = async (page: Page) => {
  await startFile(page)
  await page.getByRole('textbox', { name: 'Artist' }).fill(song.artist)
}
const acceptingFiles = {
  'GET /api/v1/songs': () => ({ json: { songs: [], next_cursor: null, add_to: addTo } }),
  [`GET /api/v1/songs/${song.id}`]: () => ({ json: { ...song, add_to: addTo } }),
  [addSong]: () => ({ status: 201, json: song }),
}
const startLink = (page: Page) => named('Add a link')(page).click()
const startCorrection = (page: Page) => named('Correct')(page).click()
const startAdding = (page: Page) => named('Add to a song')(page).click()
const startNote = (page: Page) => named('Add a note to lead.gp')(page).click()
const startRename = (page: Page) => named('Rename')(page).click()

interface Action {
  name: string
  path: string
  // routes answer what the page needs besides the action.
  routes?: Record<string, Responder>
  // prepare brings the page to where the action can be started.
  prepare?: (page: Page) => Promise<void>
  button: string
  // again is the name of the button after a refusal, when that is another one.
  again?: string
  request: string
  // accepted answers the action when the service accepts it; an action whose button goes then has none.
  accepted?: Responder
}

const actions: Action[] = [
  {
    name: 'saving the name',
    path: '/settings/account',
    button: 'Save name',
    request: 'PATCH /api/v1/me',
    accepted: () => ({ json: me }),
  },
  {
    name: 'changing the password',
    path: '/settings/account',
    button: 'Change password',
    request: 'PUT /api/v1/me/password',
    accepted: done,
  },
  {
    name: 'downloading the data',
    path: '/settings/account',
    button: 'Download my data',
    request: 'POST /api/v1/me/export',
    accepted: () => ({ json: {} }),
  },
  {
    name: 'creating an invite',
    path: '/settings/admin/users',
    button: 'Create invite',
    request: 'POST /api/v1/admin/invites',
    accepted: issued,
  },
  {
    name: 'saving an identity provider',
    path: '/settings/admin/providers',
    prepare: editProvider,
    button: 'Save provider',
    request: saveProvider,
  },
  {
    name: 'having a library read',
    path: '/settings/admin/libraries',
    button: 'Read now',
    request: `POST /api/v1/admin/libraries/${library.id}/read`,
    accepted: done,
  },
  {
    name: 'renaming a library',
    path: '/settings/admin/libraries',
    prepare: startRename,
    button: 'Save name',
    request: renameLibrary,
  },
  {
    name: 'adding a paper book',
    path: '/library',
    prepare: startBook,
    button: 'Add book',
    request: addBook,
  },
  {
    name: 'sorting a folder',
    path: '/library/to-sort',
    prepare: startSorting,
    button: 'Save',
    request: decide,
  },
  {
    name: 'undoing a decision',
    path: '/library/to-sort',
    button: 'Undo',
    request: undo,
    accepted: done,
  },
  {
    name: 'separating a folder from an entry',
    path: entryPage,
    button: 'Separate',
    request: undo,
    accepted: done,
  },
  {
    name: 'correcting an entry',
    path: entryPage,
    prepare: startChange,
    button: 'Save',
    request: change,
  },
  {
    name: 'adding a search site',
    path: '/settings/search-sites',
    prepare: startSite,
    button: 'Add site',
    request: saveSites,
  },
  {
    name: 'adding a song',
    path: '/',
    prepare: startSong,
    button: 'Add song',
    request: addSong,
  },
  {
    name: 'adding a link to a song',
    path: songPage,
    prepare: startLink,
    button: 'Add link',
    request: addLink,
  },
  {
    name: 'correcting a song',
    path: songPage,
    prepare: startCorrection,
    button: 'Save song',
    request: correctSong,
  },
  {
    name: 'saving the note of something that a song has',
    path: songPage,
    routes: withEntry,
    prepare: startNote,
    button: 'Save note',
    request: attach,
  },
  {
    name: 'adding something from the Library to a song',
    path: songPage,
    routes: {
      'GET /api/v1/library/entries': () => ({
        json: { results: [{ ...attached, songs: [] }], next_cursor: null },
      }),
    },
    prepare: (page) => named('Add from the Library')(page).click(),
    button: 'Add',
    request: attach,
  },
  {
    name: 'making a song of an entry',
    path: entryPage,
    routes: asTab,
    button: 'Make it a song',
    request: addSong,
  },
  {
    name: 'adding an entry to a song',
    path: entryPage,
    routes: asTab,
    prepare: startAdding,
    button: addToSong,
    request: attach,
  },
  {
    name: 'detaching something from a song',
    path: songPage,
    routes: withEntry,
    button: 'Detach lead.gp',
    request: detach,
  },
  {
    name: 'adding a file to a song',
    path: songPage,
    routes: acceptingFiles,
    prepare: startFile,
    button: 'Add file',
    again: 'Try again',
    request: addFile,
  },
  {
    name: 'adding a file on the start page',
    path: '/',
    routes: acceptingFiles,
    prepare: startNamedFile,
    button: 'Add file',
    again: 'Try again',
    request: addFile,
  },
  {
    name: 'completing an invite link',
    path: '/link#made-up',
    routes: openLink('invite'),
    button: 'Create account',
    request: 'POST /api/v1/links/complete',
  },
  {
    name: 'signing in',
    path: '/sign-in',
    routes: signedOut,
    button: 'Sign in',
    request: 'POST /api/v1/auth/sign-in',
  },
]

for (const action of actions) {
  const answers = { refused: broken, ...(action.accepted ? { accepted: action.accepted } : {}) }
  for (const [outcome, answer] of Object.entries(answers)) {
    test(`${action.name} keeps the focus on the button, when ${outcome}`, async ({ page }) => {
      const api = await open(page, action.path, { ...action.routes, [action.request]: answer })
      await action.prepare?.(page)
      const button = named(action.button)(page)
      const release = api.hold(action.request)
      await button.focus()

      // While the answer is awaited the button says that it is not available, and a second press sends nothing.
      await page.keyboard.press('Enter')
      await expect(button).toBeDisabled()
      await expect(button).toBeFocused()
      await page.keyboard.press('Enter')
      release()

      const answered = named((outcome === 'refused' && action.again) || action.button)(page)
      await expect(answered).toBeEnabled()
      await expect(answered).toBeFocused()
      expect(api.count(action.request)).toBe(1)
    })
  }
}

interface RefusedField {
  name: string
  path: string
  routes: Record<string, Responder>
  prepare?: (page: Page) => Promise<void>
  button: string
  field: string
}

const refusedFields: RefusedField[] = [
  {
    name: 'a refused display name',
    path: '/settings/account',
    routes: { 'PATCH /api/v1/me': () => problem(422, 'invalid_display_name') },
    button: 'Save name',
    field: 'Display name',
  },
  {
    name: 'a wrong current password',
    path: '/settings/account',
    routes: { 'PUT /api/v1/me/password': () => problem(403, 'invalid_credentials') },
    button: 'Change password',
    field: 'Current password',
  },
  {
    name: 'an address that is taken',
    path: '/settings/admin/users',
    routes: { 'POST /api/v1/admin/invites': () => problem(409, 'email_taken') },
    button: 'Create invite',
    field: 'Email',
  },
  {
    name: 'a wrong client secret of a provider',
    path: '/settings/admin/providers',
    routes: {
      [saveProvider]: () =>
        problem(422, 'invalid_provider', ['client_secret', 'Enter the client secret.']),
    },
    prepare: editProvider,
    button: 'Save provider',
    field: 'New client secret',
  },
  {
    name: 'a refused name of a library',
    path: '/settings/admin/libraries',
    routes: { [renameLibrary]: () => problem(422, 'invalid_library', ['name', 'Enter a name.']) },
    prepare: startRename,
    button: 'Save name',
    field: 'Name',
  },
  {
    name: 'a refused title of a paper book',
    path: '/library',
    routes: { [addBook]: () => problem(422, 'invalid_entry', ['title', 'Enter a title.']) },
    prepare: startBook,
    button: 'Add book',
    field: 'Title',
  },
  {
    name: 'a refused title of an entry',
    path: entryPage,
    routes: { [change]: () => problem(422, 'invalid_entry', ['title', 'Enter a title.']) },
    prepare: startChange,
    button: 'Save',
    field: 'Title',
  },
  {
    name: 'a refused address of a search site',
    path: '/settings/search-sites',
    routes: {
      [saveSites]: () => problem(422, 'invalid_search_site', ['sites.3.url', 'Enter an address.']),
    },
    prepare: startSite,
    button: 'Add site',
    field: 'Address',
  },
  {
    name: 'a refused title of a new song',
    path: '/',
    routes: { [addSong]: () => problem(422, 'invalid_song', ['title', 'Enter a title.']) },
    prepare: startSong,
    button: 'Add song',
    field: 'Title',
  },
  {
    name: 'a refused title of the song of a file',
    path: '/',
    routes: {
      ...acceptingFiles,
      [addSong]: () => problem(422, 'invalid_song', ['title', 'Enter a title.']),
    },
    prepare: startNamedFile,
    button: 'Add file',
    field: 'Title',
  },
  {
    name: 'a refused title of a corrected song',
    path: songPage,
    routes: { [correctSong]: () => problem(422, 'invalid_song', ['title', 'Enter a title.']) },
    prepare: startCorrection,
    button: 'Save song',
    field: 'Title',
  },
  {
    name: 'a refused note',
    path: songPage,
    routes: { ...withEntry, [attach]: () => problem(422, 'invalid_song', ['note', 'Too long.']) },
    prepare: startNote,
    button: 'Save note',
    field: 'Note',
  },
  {
    name: 'a refused note of an entry that is added to a song',
    path: entryPage,
    routes: { ...asTab, [attach]: () => problem(422, 'invalid_song', ['note', 'Too long.']) },
    prepare: startAdding,
    button: addToSong,
    field: 'Note',
  },
  {
    name: 'a refused address of a link',
    path: songPage,
    routes: { [addLink]: () => problem(422, 'invalid_link', ['url', 'Enter an address.']) },
    prepare: startLink,
    button: 'Add link',
    field: 'Address',
  },
  {
    name: 'a weak password on a link',
    path: '/link#made-up',
    routes: {
      ...openLink('invite'),
      'POST /api/v1/links/complete': () => problem(422, 'weak_password'),
    },
    button: 'Create account',
    field: 'Password',
  },
]

for (const refused of refusedFields) {
  test(`${refused.name} gets the focus`, async ({ page }) => {
    await open(page, refused.path, refused.routes)
    await refused.prepare?.(page)

    await named(refused.button)(page).press('Enter')

    const field = page.getByRole('textbox', { name: refused.field }).or(
      // A password field has no role.
      page.locator('input[type="password"]').and(page.getByLabel(refused.field)),
    )
    await expect(field).toBeFocused()
    await expect(field).toHaveAttribute('aria-invalid', 'true')
  })
}

// press uses a control that the answer takes away.
async function press(control: Locator) {
  await control.press('Enter')
  await expect(control).toHaveCount(0)
}

test('a saved identity provider gives the focus back to what opened its dialog', async ({
  page,
}) => {
  await open(page, '/settings/admin/providers', { [saveProvider]: () => ({ json: provider }) })
  await named('Edit')(page).press('Enter')

  await named('Save provider')(page).press('Enter')

  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(named('Edit')(page)).toBeFocused()
})

test('a file that is added gives the focus back to what opened its dialog', async ({ page }) => {
  await open(page, songPage, {
    ...acceptingFiles,
    ...added({ ...song, add_to: addTo }),
  })
  await startFile(page)

  await named('Add file')(page).press('Enter')

  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(named('Add a file')(page)).toBeFocused()
})

test('a file that is added on the start page gives the focus to the title of its song', async ({
  page,
}) => {
  await open(page, '/', { ...acceptingFiles, ...added() })
  await startNamedFile(page)

  await named('Add file')(page).press('Enter')

  await expect(heading(page, song.title)).toBeFocused()
})

test('an entry that becomes a song gives the focus to the title of the song', async ({ page }) => {
  await open(page, entryPage, {
    ...asTab,
    [addSong]: () => ({ status: 201, json: song }),
    [attach]: () => ({ json: song }),
  })
  await press(named('Make it a song')(page))

  await expect(page).toHaveURL(songPage)
  await expect(heading(page, song.title)).toBeFocused()
})

test('an entry that is added to a new song gives the focus back to what opened its dialog', async ({
  page,
}) => {
  await open(page, entryPage, {
    ...asTab,
    [addSong]: () => ({ status: 201, json: song }),
    [attach]: () => ({ json: song }),
  })
  await named('Add to a song')(page).press('Enter')
  await expect(page.getByRole('searchbox', { name: 'Search your songs' })).toBeFocused()

  // Escape closes the dialog of the new song only.
  await named('New song')(page).press('Enter')
  await expect(page.getByRole('textbox', { name: 'Title' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(named('New song')(page)).toBeFocused()

  await named('New song')(page).press('Enter')
  await page.getByRole('textbox', { name: 'Title' }).fill(song.title)
  await page.keyboard.press('Enter')

  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(named('Add to a song')(page)).toBeFocused()
})

test('what is detached from a song gives the focus to Undo, and that to the title', async ({
  page,
}) => {
  await open(page, songPage, {
    ...withEntry,
    [detach]: () => ({ json: song }),
    [attach]: () => ({ json: { ...song, entries: [attached] } }),
  })

  await press(named('Detach lead.gp')(page))
  await expect(named('Undo')(page)).toBeFocused()

  await press(named('Undo')(page))
  await expect(heading(page, song.title)).toBeFocused()
})

test('a song that is deleted gives the focus to the heading of the songs', async ({ page }) => {
  await open(page, songPage, { [deleteSong]: () => ({ status: 204 }) })
  await named('Delete song')(page).press('Enter')
  const question = page.getByRole('alertdialog')
  await expect(named('Cancel')(page)).toBeFocused()

  await question.getByRole('button', { name: 'Delete song' }).press('Enter')

  await expect(heading(page, 'Songs')).toBeFocused()
})

test('a name that another song has leads to that song, whose title gets the focus', async ({
  page,
}) => {
  const other = { ...song, id: '6f2b1c3d-7a41-4d0e-8c55-1b9e0d3f4a67', title: 'Blue Door' }
  await open(page, songPage, {
    [`GET /api/v1/songs/${other.id}`]: () => ({ json: other }),
    [correctSong]: () => ({
      status: 409,
      json: { code: 'song_exists', detail: 'You have another one.', song_id: other.id },
    }),
  })
  await startCorrection(page)
  await named('Save song')(page).press('Enter')

  await page.getByRole('link', { name: 'Go to that song' }).press('Enter')

  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(heading(page, other.title)).toBeFocused()
})

// A browser takes the focus from a button that is moved in the page, so both directions are tried, to the end.
test('a search site that is moved keeps the focus on its button', async ({ page }) => {
  let order = sites
  await open(page, '/settings/search-sites', { [saveSites]: () => ({ json: { sites: order } }) })
  const listed = page.getByRole('list', { name: 'Search sites' }).getByRole('heading')

  for (const [name, next] of [
    ['Move up: Wide Web', [0, 2, 1]],
    ['Move up: Wide Web', [2, 0, 1]],
    ['Move down: Wide Web', [0, 2, 1]],
    ['Move down: Wide Web', [0, 1, 2]],
  ] as const) {
    order = next.map((index) => sites[index]!)
    await named(name)(page).press('Enter')

    await expect(listed).toHaveText(order.map((site) => site.name))
    await expect(named(name)(page)).toBeFocused()
  }
})

test('a folder that is sorted leaves the focus on the heading, as its item goes', async ({
  page,
}) => {
  let items = [item]
  await open(page, '/library/to-sort', {
    'GET /api/v1/library/unsorted': () => ({
      json: { items, next_cursor: null, total: items.length, libraries: 1 },
    }),
    [decide]: () => {
      items = []

      return { json: { ...item, choice: 'left_out', entry: null } }
    },
  })
  await named('Sort')(page).press('Enter')
  await expect(page.getByRole('radio', { name: 'Songs by artist' })).toBeFocused()
  await page.getByRole('radio', { name: 'Leave it out' }).check()

  await named('Save')(page).press('Enter')

  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(heading(page, 'To sort')).toBeFocused()
})

test('a revoked invite leaves the focus on the heading of the invites', async ({ page }) => {
  let invites = [invite]
  await open(page, '/settings/admin/users', {
    'GET /api/v1/admin/users': () => ({ json: { users: [], invites } }),
    [`DELETE /api/v1/admin/invites/${invite.id}`]: () => {
      invites = []

      return done()
    },
  })
  await named('Revoke invite')(page).press('Enter')

  await press(page.getByRole('alertdialog').getByRole('button', { name: 'Revoke invite' }))

  await expect(heading(page, 'Pending invites')).toBeFocused()
})

test('a new invite link that is put away leaves the focus on the heading', async ({ page }) => {
  await open(page, '/settings/admin/users', { 'POST /api/v1/admin/invites': issued })
  await named('Create invite')(page).press('Enter')

  await press(named('Done')(page))

  await expect(heading(page, 'Invite someone')).toBeFocused()
})

interface GoneForm {
  name: string
  path: string
  routes: Record<string, Responder>
  // off is the refusal after which the instance says that password sign-in is off.
  off?: string
  button: string
  heading: string
}

// Refusals that take the form, or its button, away.
const goneForms: GoneForm[] = [
  {
    name: 'a link that turned out to be used',
    path: '/link#made-up',
    routes: {
      ...openLink('reset'),
      'POST /api/v1/links/complete': () => problem(410, 'link_gone'),
    },
    button: 'Set password',
    heading: 'This link cannot be used',
  },
  {
    name: 'a reset after password sign-in was turned off',
    path: '/link#made-up',
    routes: {
      ...openLink('reset'),
      'POST /api/v1/links/complete': () => problem(403, 'password_sign_in_off'),
    },
    off: 'POST /api/v1/links/complete',
    button: 'Set password',
    heading: 'Password sign-in is off',
  },
  {
    name: 'a sign-in after password sign-in was turned off',
    path: '/sign-in',
    routes: {
      ...signedOut,
      'POST /api/v1/auth/sign-in': () => problem(403, 'password_sign_in_off'),
    },
    off: 'POST /api/v1/auth/sign-in',
    button: 'Sign in',
    heading: 'Sign in',
  },
  {
    name: 'a password change after password sign-in was turned off',
    path: '/settings/account',
    routes: { 'PUT /api/v1/me/password': () => problem(403, 'password_sign_in_off') },
    off: 'PUT /api/v1/me/password',
    button: 'Change password',
    heading: 'Account',
  },
]

for (const gone of goneForms) {
  test(`${gone.name} leaves the focus on the heading`, async ({ page }) => {
    let on = true
    const routes: Record<string, Responder> = {
      'GET /api/v1/auth/options': () => ({
        json: { password_sign_in: on, passkeys: false, providers: [] },
      }),
      ...gone.routes,
    }
    if (gone.off) {
      const refuse = routes[gone.off]!
      routes[gone.off] = () => {
        on = false

        return refuse()
      }
    }
    await open(page, gone.path, routes)

    await press(named(gone.button)(page))

    // The page of the account has a heading for all its settings above its own.
    await expect(heading(page, gone.heading)).toBeFocused()
  })
}
