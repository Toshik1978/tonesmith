import { expect, test, type Page } from '@playwright/test'

import { adminPassword } from './global-setup'
import { colourOf, controlsOf, expectNoViolations, expectToFit, themes, useTheme } from './helpers'
import { administrators } from './signUp'

const publicURL = process.env.TONESMITH_PUBLIC_URL!

// A token of the right shape that no link has.
const noSuchToken = 'A'.repeat(43)

// The button of the menu in the top bar: named after the account that is signed in, and Menu for a visitor.
const account = 'Account: Ada Admin'

// Where a form has a label above its field, the label is a line of text and the field is what a finger presses. A radio
// button, such as those of the theme in the menu, is still pressed by its label.
const fieldsAndButtons = (page: Page) =>
  page.locator(
    'a:visible, button:visible, select:visible, input:not([type="radio"]):visible, label:has(input):visible',
  )

// The pages of the application need a session: that of the administrator that global-setup.ts made.
test.use({ storageState: process.env.TONESMITH_E2E_SESSION })

// No screen asks another site for anything or breaks the Content-Security-Policy of the service, whatever a test of this
// file opens: a screen, a menu or a dialog. The listeners are on the context, so a page that a test opens later counts
// too. A request is seen before a test can answer or abort it, also one that the policy then stops. The browser says on
// the console what the policy stops, unless the code catches the error, as a try around new Function does. The document
// still gets an event then, which a script in every page writes to the console.
let strayRequests: string[]
let policyViolations: string[]

test.beforeEach(async ({ context }) => {
  strayRequests = []
  policyViolations = []
  context.on('request', (request) => {
    const url = new URL(request.url())
    // What a data: or blob: address holds is not asked of any site.
    if (!['data:', 'blob:'].includes(url.protocol) && url.origin !== new URL(publicURL).origin) {
      strayRequests.push(`${request.frame().url()} asked for ${url.href}`)
    }
  })
  context.on('console', (message) => {
    if (/content.security.policy/i.test(message.text())) {
      policyViolations.push(`${message.page()?.url()}: ${message.text()}`)
    }
  })
  await context.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(
        `Content-Security-Policy: ${event.violatedDirective} blocked ${event.blockedURI}`,
      )
    })
  })
})

test.afterEach(async ({ context }) => {
  // The event of a violation comes after what broke the policy, so maybe after the last step of a test. A turn of every
  // page lets it, and its message, come before the lists are read.
  for (const page of context.pages()) {
    await page.evaluate(() => new Promise((resolve) => setTimeout(resolve)))
  }
  expect.soft(strayRequests, 'requests to another site').toEqual([])
  expect.soft(policyViolations, 'violations of the Content-Security-Policy').toEqual([])
})

const pages = [
  { path: '/', heading: 'Songs', controls: fieldsAndButtons, current: 'Songs' },
  { path: '/library', heading: 'Library', controls: fieldsAndButtons, current: 'Library' },
  { path: '/library/to-sort', heading: 'To sort', controls: fieldsAndButtons, current: 'To sort' },
  // Addresses of a folder, a song and an entry that there are not.
  {
    path: '/library/folder?library=00000000-0000-4000-8000-000000000001&path=Old',
    heading: 'Folder not found',
    controls: fieldsAndButtons,
    current: 'To sort',
  },
  {
    path: '/songs/00000000-0000-4000-8000-000000000001',
    heading: 'Song not found',
    controls: fieldsAndButtons,
    current: 'Songs',
  },
  {
    path: '/library/entries/00000000-0000-4000-8000-000000000001',
    heading: 'Entry not found',
    controls: fieldsAndButtons,
    current: 'Library',
  },
  { path: '/no/such/page', heading: 'Page not found' },
  { path: '/settings', heading: 'Account', controls: fieldsAndButtons },
  { path: '/settings/security', heading: 'Security', controls: fieldsAndButtons },
  { path: '/settings/identities', heading: 'Linked identities', controls: fieldsAndButtons },
  { path: '/settings/sessions', heading: 'Sessions', controls: fieldsAndButtons },
  { path: '/settings/search-sites', heading: 'Search sites', controls: fieldsAndButtons },
  { path: '/settings/admin/users', heading: 'Users', controls: fieldsAndButtons },
  { path: '/settings/admin/providers', heading: 'Identity providers', controls: fieldsAndButtons },
  { path: '/settings/admin/instance', heading: 'Instance settings', controls: fieldsAndButtons },
  { path: '/settings/admin/libraries', heading: 'Libraries', controls: fieldsAndButtons },
  {
    path: '/settings/admin/security-events',
    heading: 'Security events',
    controls: fieldsAndButtons,
  },
  // A link that is opened where somebody is signed in.
  { path: `/link#${noSuchToken}`, heading: 'Someone is already signed in' },
]

// aroundMenu is where axe looks while the menu is open: the whole top bar, with the button that opened it. On a phone it
// is the menu alone, as axe takes what the menu covers in the middle of the page as covering the bar at the bottom, too.
const aroundMenu = (width: number) => (width < 720 ? '[data-menu]' : 'header')

for (const { path, heading, controls = controlsOf, current = '' } of pages) {
  for (const width of [360, 1280]) {
    test(`${path} fits ${width} px and is accessible in both themes, with the menu closed and open`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 800 })
      await page.goto(path)
      await expect(page.getByRole('heading', { name: heading, exact: true })).toBeVisible()
      // The sections are there on every page, and one is current on its own pages only.
      const sections = page.getByRole('navigation', { name: 'Main', exact: true })
      await expect(sections.getByRole('link')).toHaveText(['Songs', 'Library', 'To sort'])
      await expect(sections.locator('[aria-current="page"]')).toHaveText(current ? [current] : [])
      await expectToFit(page, width, controls(page))
      await expectNoViolations(page)

      await page.getByRole('button', { name: account }).click()
      await expect(page.locator('[data-menu]')).toContainText(administrators().shared)
      await expect(page.locator('[data-menu]')).toContainText('Version')
      await expectToFit(page, width, controls(page))
      await expectNoViolations(page, { within: aroundMenu(width) })
    })
  }
}

// longSites answers with search sites whose names take the most room.
const longSites = (page: Page) =>
  page.route('**/api/v1/me/search-sites', (route) =>
    route.fulfill({
      json: {
        sites: ['Extraordinarilylongnamedplaceholdersites', 'Tab Shelf', 'Wide Web'].map(
          (name) => ({ name, url: 'https://example.com/?q={query}+{kind}' }),
        ),
      },
    }),
  )

// What a user adds to a song, and the libraries that take it.
const madeUpTab = {
  name: `${'copper_lantern_road_'.repeat(4)}.gp`,
  mimeType: 'application/octet-stream',
  buffer: Buffer.from('made up'),
}
const folders = ['a', 'b'].map((end) => ({
  id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9e${end}`,
  name: 'Donaudampfschifffahrtselektrizitätenhauptbetriebswerkbibliothek',
}))

// The start page with what takes the most room. The answers are made up, so that nothing is left in the database.
for (const width of [320, 360, 1280]) {
  test(`the songs and what a search finds fit ${width} px and are accessible in both themes`, async ({
    page,
  }) => {
    const long = {
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      title: 'Donaudampfschifffahrtselektrizitätenhauptbetriebswerk in the Morning',
      artist: 'The Extraordinarilylongnamedplaceholderorchestra of Somewhere',
    }
    const other = { id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ab', title: 'Untold', artist: '' }
    const has = ['tab', 'track', 'video', 'document', 'book', 'course', 'lesson', 'link']
    const songs = [
      { ...long, has },
      { ...other, has: ['link'] },
    ]
    const drill = {
      entry_id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ac',
      kind: 'track',
      title: 'Morning drill',
      person: 'Jane Example',
      guessed: true,
      shared: true,
      missing: false,
      reason: 'name',
      file: null,
      single_file: {
        id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ad',
        name: 'drill.mp3',
        opens_as: 'audio',
      },
      songs: [{ ...long, id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ae' }],
    }
    // This one can become a song, which is refused.
    const loose = {
      ...drill,
      entry_id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9af',
      title: long.title,
      songs: [],
    }
    await page.route('**/api/v1/library/entries/*', (route) =>
      route.fulfill({
        status: 404,
        contentType: 'application/problem+json',
        json: { code: 'made_up', detail: 'The action was refused.' },
      }),
    )
    await page.route('**/api/v1/songs*', (route) =>
      route.fulfill({ json: { songs, next_cursor: 'more', add_to: folders } }),
    )
    await page.route('**/api/v1/songs/recent', (route) => route.fulfill({ json: { songs } }))
    await longSites(page)
    await page.route('**/api/v1/library/entries*', (route) =>
      route.fulfill({
        json: {
          results: [drill, loose],
          next_cursor: 'more',
          has_libraries: true,
          unreachable_libraries: [],
        },
      }),
    )
    await page.setViewportSize({ width, height: 800 })

    await page.goto('/')
    await expect(page.getByRole('list', { name: 'Opened last' })).toContainText(long.title)
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await page.getByRole('searchbox', { name: 'Search' }).fill('morning')
    await expect(page.getByRole('list', { name: 'In the Library' })).toContainText(
      `Song: ${long.title}`,
    )
    await expect(page.getByRole('link', { name: /^Search .* for “morning”/ })).toHaveCount(3)
    await page.getByRole('button', { name: `Make it a song: ${long.title}` }).click()
    await expect(page.getByRole('main').getByRole('alert')).toHaveText('The action was refused.')
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await page.getByRole('button', { name: 'New song' }).click()
    const dialog = page.getByRole('dialog', { name: 'New song' })
    await expectToFit(page, width, dialog.locator('button, input'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')

    // The service itself is asked what the file says, which is nothing.
    await page.getByRole('button', { name: 'Add a file' }).click()
    const adding = page.getByRole('dialog', { name: 'Add a file' })
    const facts = page.waitForResponse('**/api/v1/songs/file-facts?*')
    await adding.getByLabel('File').setInputFiles({ ...madeUpTab, name: 'Paper Lanterns.gp' })
    expect((await facts).status()).toBe(200)
    await expect(adding.getByRole('textbox', { name: 'Title' })).toHaveValue('Paper Lanterns')
    await adding.getByRole('button', { name: 'Add file' }).click()
    await expect(adding.getByRole('textbox', { name: 'Artist' })).toBeFocused()
    await expectToFit(page, width, adding.locator('button, input, select'))
    await expectNoViolations(page, { within: 'dialog[open]' })
  })
}

for (const width of [360, 1280]) {
  test(`a file on its way to a song fits ${width} px and is accessible in both themes`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 })
    await openSong(page, { add_to: folders.slice(0, 1) })
    const upload = { id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ee', size: 1000, received: 0 }
    await page.route('**/api/v1/songs/*/files', (route) =>
      route.fulfill({ status: 201, json: { ...upload, part_bytes: 20_000_000 } }),
    )
    await page.route('**/api/v1/song-uploads/*', (route) => route.fulfill({ status: 204 }))
    // The answer to the content never comes.
    await page.route('**/api/v1/song-uploads/*/parts?*', () => {})
    await page.getByRole('button', { name: 'Add a file' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a file' })
    await expect(dialog.getByLabel('File')).toBeFocused()
    await dialog.getByLabel('File').setInputFiles(madeUpTab)
    await dialog.getByRole('button', { name: 'Add file' }).press('Enter')

    await expect(dialog.getByRole('progressbar', { name: 'Sent' })).toBeVisible()
    await expectToFit(page, width, dialog.locator('button, input'))
    await expectNoViolations(page, { within: 'dialog[open]' })

    await dialog.getByRole('button', { name: 'Stop sending' }).press('Enter')
    await expect(dialog.getByRole('status')).toContainText('Sending was stopped.')
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectNoViolations(page, { within: 'dialog[open]' })
  })
}

// openSong opens the page of a song that has something of every kind, with what more says in its place. The answers are
// made up, so that nothing is left in the database.
async function openSong(page: Page, more: object = {}) {
  const long = 'copper_lantern_road_backing_track_without_rhythm_guitar_take_seven_final'
  const entry = (number: number, kind: string, name: string, opens_as = 'download') => ({
    entry_id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9b${number}`,
    kind,
    title: 'Forty Roads for Six Strings',
    person: 'Jane Example',
    guessed: false,
    shared: false,
    missing: false,
    reason: null,
    file: null,
    single_file: name
      ? { id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9c${number}`, name, opens_as }
      : null,
    file_name: name,
    tuning: '',
    note: '',
    automatic: true,
  })
  const link = (number: number, kind: string, name: string) => ({
    id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9d${number}`,
    kind,
    name,
    url: `https://${'long-road.'.repeat(6)}example.com/${number}`,
  })
  await page.route('**/api/v1/songs/*', (route) =>
    route.fulfill({
      json: {
        id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
        title: 'Donaudampfschifffahrtselektrizitätenhauptbetriebswerk in the Morning',
        artist: 'The Extraordinarilylongnamedplaceholderorchestra of Somewhere',
        entries: [
          { ...entry(1, 'tab', `${long}.gp`), tuning: 'D A D G B E' },
          { ...entry(2, 'tab', 'lost.gp'), single_file: null, missing: true },
          entry(3, 'track', `${long}.mp3`, 'audio'),
          entry(4, 'video', 'take.mp4', 'video'),
          entry(5, 'document', 'sheet.pdf', 'pdf'),
          { ...entry(6, 'book', ''), note: 'page 42' },
          entry(7, 'course', ''),
        ],
        links: [link(1, 'tab', long), link(2, 'lesson', ''), link(3, 'page', 'About it')],
        missing: ['tab', 'track', 'lesson'],
        add_to: [],
        unreachable_libraries: [{ name: 'Guitar', last_read_at: '2026-01-02T03:04:05Z' }],
        ...more,
      },
    }),
  )
  await longSites(page)
  await page.goto('/songs/5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa')
  await expect(page.getByRole('heading', { name: 'What is missing' })).toBeVisible()
}

for (const width of [320, 360, 1280]) {
  test(`the page of a song fits ${width} px and is accessible in both themes`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await openSong(page)
    await expectToFit(page, width, fieldsAndButtons(page))
    const lefts = await page
      .locator('main [data-thing]')
      .evaluateAll((all) => all.map((one) => one.getBoundingClientRect().left))
    expect(new Set(lefts).size).toBe(width === 1280 ? 3 : 1)
    // A long name breaks inside its block.
    const wider = await page
      .locator('[data-kind]:has([data-name])')
      .evaluateAll((all) => all.map((one) => one.scrollWidth - one.clientWidth))
    expect(wider).toEqual(Array(10).fill(0))
    await expect(page.getByRole('link', { name: /^Search .* for a / })).toHaveCount(9)
    await expectNoViolations(page)

    await page.getByRole('button', { name: 'Add a link to a tab' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a link' })
    await expectToFit(page, width, dialog.locator('button, input, select'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')

    // The file is not there: the player says so, over a page that still fits.
    await page.getByRole('button', { name: /^Play copper/ }).click()
    await expect(page.getByRole('region', { name: 'Player' }).getByRole('alert')).toBeVisible()
    await expect(page.locator('[data-thing]').nth(2)).toContainText('In the player')
    // "Go to the player" shows only with the focus.
    await expectToFit(page, width, page.locator('main a:visible'))
    await expectNoViolations(page)
  })
}

for (const width of [320, 360, 1280]) {
  test(`what changes a song fits ${width} px and is accessible in both themes`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 })
    await openSong(page)
    const press = (name: string | RegExp) => page.getByRole('button', { name }).first().click()
    const fits = async (role: 'dialog' | 'alertdialog', name: string | RegExp) => {
      const dialog = page.getByRole(role, { name })
      await expect(dialog).toBeVisible()
      await expectToFit(page, width, dialog.locator('a, button, input'))
      await expectNoViolations(page, { within: 'dialog[open]' })
      await page.keyboard.press('Escape')
      await expect(dialog).toBeHidden()
    }

    await page.route('**/api/v1/songs/*', (route) =>
      route.request().method() === 'PATCH'
        ? route.fulfill({
            status: 409,
            contentType: 'application/problem+json',
            json: {
              code: 'song_exists',
              detail: 'You have another song with this title and artist.',
              song_id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ab',
            },
          })
        : route.fallback(),
    )
    await press('Correct')
    await press('Save song')
    await expect(page.getByRole('link', { name: 'Go to that song' })).toBeVisible()
    await fits('dialog', 'Correct title and artist')

    await press(/^Add a note to copper/)
    await fits('dialog', 'Add a note')

    const result = (number: number, title: string, name: string) => ({
      entry_id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9b${number}`,
      kind: 'tab',
      title,
      person: 'The Extraordinarilylongnamedplaceholderorchestra of Somewhere',
      single_file: { id: `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9c${number}`, name, opens_as: 'pdf' },
      songs: [],
    })
    await page.route('**/api/v1/library/entries*', (route) =>
      route.fulfill({
        json: {
          results: [
            result(1, 'Long Road', 'lead.gp'),
            result(9, 'Donaudampfschifffahrtselektrizitätenhauptbetriebswerk', madeUpTab.name),
          ],
          next_cursor: null,
        },
      }),
    )
    await page.route('**/api/v1/songs/*/entries/*', (route) =>
      route.fulfill({
        status: 409,
        contentType: 'application/problem+json',
        json: { code: 'too_many', detail: 'This song has the most entries allowed.' },
      }),
    )
    await press('Add from the Library')
    await page.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByRole('dialog').getByRole('alert')).toBeVisible()
    await fits('dialog', 'Add from the Library')

    await press('Delete song')
    await fits('alertdialog', /^Delete Donau/)

    await page.unroute('**/api/v1/songs/*/entries/*')
    await page.route('**/api/v1/songs/*/entries/*', async (route) => {
      const song = await page.evaluate(async () =>
        (await fetch(`/api/v1${location.pathname}`)).json(),
      )
      await route.fulfill({ json: { ...song, entries: song.entries.slice(1) } })
    })
    await press(/^Detach copper/)
    await expect(page.getByRole('button', { name: 'Undo' })).toBeFocused()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)
  })
}

for (const width of [320, 360, 1280]) {
  test(`the songs of an entry and the dialog for another fit ${width} px and are accessible in both themes`, async ({
    page,
  }) => {
    const id = (end: string) => `5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9${end}`
    const long = {
      id: id('aa'),
      title: 'Donaudampfschifffahrtselektrizitätenhauptbetriebswerk in the Morning',
      artist: 'The Extraordinarilylongnamedplaceholderorchestra of Somewhere',
    }
    const other = { id: id('ab'), title: 'Untold', artist: '' }
    const names = { kind: 'tab', title: long.title, person: long.artist, description: '' }
    const entry = {
      ...names,
      id: id('ac'),
      read: names,
      corrected: [],
      guessed: false,
      shared: true,
      by_hand: false,
      paper: false,
      own_paper: false,
      folders: [],
      unreachable_libraries: [],
      songs: [] as object[],
    }
    const refuse = { status: 409, contentType: 'application/problem+json' }
    await page.route('**/api/v1/library/entries/*', (route) => route.fulfill({ json: entry }))
    await page.route('**/api/v1/songs*', (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({ ...refuse, json: { code: 'too_many', detail: 'Too many songs.' } })
        : route.fulfill({
            json: {
              songs: [long, other].map((song) => ({ ...song, has: ['tab'] })),
              next_cursor: 'more',
              add_to: [],
            },
          }),
    )
    await page.route('**/api/v1/songs/*/entries/*', (route) =>
      route.fulfill({ ...refuse, json: { code: 'too_many', detail: 'Too many entries.' } }),
    )
    await page.setViewportSize({ width, height: 800 })
    await page.goto(`/library/entries/${entry.id}`)
    await expect(page.getByText('It is in none of your songs yet.')).toBeVisible()
    await page.getByRole('button', { name: 'Make it a song' }).click()
    await expect(page.getByRole('main').getByRole('alert')).toHaveText('Too many songs.')
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    entry.songs = [other]
    await page.reload()
    await expect(page.getByRole('list', { name: 'Songs' })).toContainText('Untold')
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    // High enough for the whole dialog, as axe cannot measure a line that its edge cuts.
    await page.setViewportSize({ width, height: 1200 })
    await page.getByRole('button', { name: 'Add to a song' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add to a song' })
    await expect(dialog.getByText('Has it already')).toBeVisible()
    await dialog.getByRole('button', { name: `Add to ${long.title}` }).click()
    await expect(dialog.getByRole('alert')).toHaveText('Too many entries.')
    await expectToFit(page, width, dialog.locator('button, input'))
    await expectNoViolations(page, { within: 'dialog[open]' })

    await dialog.getByRole('button', { name: 'New song' }).click()
    const adding = page.getByRole('dialog', { name: 'New song' })
    await expect(adding.getByRole('textbox', { name: 'Title' })).toBeFocused()
    await expectToFit(page, width, adding.locator('button, input'))
    await page.keyboard.press('Escape')
    await expect(adding).toBeHidden()
    await expect(dialog).toBeVisible()
  })
}

test('a song without anything is accessible in both themes', async ({ page }) => {
  await openSong(page, {
    artist: '',
    entries: [],
    links: [],
    add_to: folders,
    unreachable_libraries: [],
  })
  await expect(page.getByRole('heading', { name: 'What you have' })).toHaveCount(0)
  await expect(page.getByText('A song needs an artist')).toBeVisible()
  await expectNoViolations(page)
})

test('a song has a block in the colour of each kind, and a dashed outline for what is missing', async ({
  page,
}) => {
  await openSong(page)
  // The first control of each block, by keyboard: its focus outline has the colour of the text.
  const colours = { Tab: 'tab', Track: 'track', Video: 'lesson', Document: 'note', Book: 'book' }
  for (const theme of themes) {
    await useTheme(page, theme)
    for (const [name, token] of Object.entries(colours)) {
      const block = page
        .locator('[data-kind]')
        .filter({ has: page.getByText(name, { exact: true }) })
        .first()
      await expect(block).toHaveCSS(
        'background-color',
        await colourOf(page, `--color-kind-${token}`),
      )
      const text = await colourOf(page, `--color-kind-${token}-foreground`)
      const control = block.locator('a, button').first()
      await control.focus()
      await page.keyboard.press('Shift+Tab')
      await page.keyboard.press('Tab')
      await expect(control).toBeFocused()
      await expect(control).toHaveCSS('color', text)
      await expect(control).toHaveCSS('outline-style', 'solid')
      await expect(control).toHaveCSS('outline-color', text)
    }
    for (const [index, token] of ['tab', 'track', 'lesson'].entries()) {
      const outline = page.locator('[data-missing]').nth(index)
      await expect(outline).toHaveCSS('border-top-style', 'dashed')
      await expect(outline).toHaveCSS(
        'border-top-color',
        await colourOf(page, `--color-kind-${token}-line`),
      )
    }
  }
})

// The search sites with what takes the most room, and without any. The answers are made up, so that nothing is left in the
// database.
for (const width of [360, 1280]) {
  test(`the search sites fit ${width} px and are accessible in both themes`, async ({ page }) => {
    let sites = Array.from({ length: 20 }, (_, index) => ({
      name: `Extraordinarilylongnamedplaceholdersit${String(index).padStart(2, '0')}`,
      url: `https://${'long-road.'.repeat(6)}example.com/${'find/'.repeat(12)}?q={query}+{kind}`,
    }))
    await page.route('**/api/v1/me/search-sites', (route) => route.fulfill({ json: { sites } }))
    await page.setViewportSize({ width, height: 800 })

    await page.goto('/settings/search-sites')
    await expect(
      page.getByRole('list', { name: 'Search sites' }).getByRole('listitem'),
    ).toHaveCount(20)
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await page.getByRole('button', { name: 'Add a site' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a search site' })
    await expectToFit(page, width, dialog.locator('button, input'))
    await expectNoViolations(page, { within: 'dialog[open]' })

    sites = []
    await page.reload()
    await expect(page.getByRole('heading', { name: 'No search site' })).toBeVisible()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)
  })
}

for (const width of [360, 1280]) {
  test(`the menu fits ${width} px with a long name and a failed sign-out, in both themes`, async ({
    page,
  }) => {
    const name = 'Maximiliane Alexandra Featherstonehaugh-Worthington'
    await page.route('**/api/v1/me', async (route) => {
      const answer = await route.fetch()
      await route.fulfill({
        response: answer,
        json: { ...(await answer.json()), display_name: name },
      })
    })
    await page.route('**/api/v1/auth/sign-out', (route) => route.fulfill({ status: 500 }))
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/')
    await page.getByRole('button', { name: `Account: ${name}` }).click()

    await page.getByRole('button', { name: 'Sign out' }).click()

    await expect(page.getByRole('alert')).toHaveText('Signing out failed. Try again.')
    await expect(page.getByRole('button', { name: 'Sign out' })).toBeFocused()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page, { within: aroundMenu(width) })
  })
}

// The dialog is left without the word typed, so nothing is deleted.
for (const width of [360, 1280]) {
  test(`the deletion of one's account asks in a dialog that fits ${width} px and is accessible`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/account')
    await page.getByRole('button', { name: 'Delete account' }).click()
    const dialog = page.getByRole('dialog', { name: 'Delete your account' })
    await dialog.getByRole('button', { name: 'Delete my account' }).click()

    await expect(dialog.getByLabel('Type DELETE to confirm')).toBeFocused()
    await expectToFit(page, width, dialog.locator('button:visible, input:visible'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('button', { name: 'Delete account' })).toBeFocused()
  })
}

// The question is answered with Escape, so the session that the other specs start with goes on.
for (const width of [360, 1280]) {
  test(`signing out everywhere asks in a dialog that fits ${width} px and is accessible`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/sessions')
    await expect(page.locator('[data-sessions-list]')).toContainText('This session')
    const button = page.getByRole('button', { name: 'Sign out everywhere' })
    await button.click()
    const question = page.getByRole('alertdialog', { name: 'Sign out everywhere?' })

    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(question).toBeHidden()
    await expect(button).toBeFocused()
  })
}

// What a change says that needs a sign-in newer than the one there is, with and without the way back. The run has no
// account without a password, so the answers about one are made up.
for (const width of [360, 1280]) {
  for (const canSignInAgain of [true, false]) {
    test(`the answer to an old sign-in fits ${width} px and is accessible (can sign in again: ${canSignInAgain})`, async ({
      page,
    }) => {
      await page.route('**/api/v1/me', async (route) => {
        const answer = await route.fetch()
        await route.fulfill({
          response: answer,
          json: {
            ...(await answer.json()),
            has_password: false,
            can_sign_in_again: canSignInAgain,
          },
        })
      })
      await page.route('**/api/v1/me/password', (route) =>
        route.fulfill({
          status: 403,
          contentType: 'application/problem+json',
          json: { code: 'reconfirmation_required' },
        }),
      )
      await page.setViewportSize({ width, height: 800 })
      await page.goto('/settings/account')
      await page.getByLabel('New password').fill('a passphrase that is never stored')

      await page.getByRole('button', { name: 'Set password' }).click()

      await expect(page.getByRole('alert')).toContainText(
        'Setting a first password needs a recent sign-in',
      )
      await expect(page.getByRole('button', { name: 'Sign out and sign in again' })).toHaveCount(
        canSignInAgain ? 1 : 0,
      )
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)
    })
  }
}

// The Users page with what takes the most room: long names, an invite, every state of an account. The answers are made
// up, so that nothing is left in the database.
for (const width of [360, 1280]) {
  test(`the users page, its dialog and its question fit ${width} px and are accessible in both themes`, async ({
    page,
  }) => {
    const name = 'Maximiliane Alexandra Featherstonehaugh-Worthington'
    const email = 'maximiliane.alexandra.featherstonehaugh-worthington@example.com'
    const expires = '2027-01-06T00:00:00Z'
    const link = `${publicURL}/link#${noSuchToken}`
    const account = {
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      email,
      display_name: name,
      status: 'disabled',
      is_admin: false,
      has_authenticator: true,
      sign_in_methods: ['password', 'passkey'],
      created_at: '2026-01-02T03:04:05Z',
      last_sign_in_at: '2026-01-03T03:04:05Z',
      reset_link_expires_at: expires,
    }
    const issued = { id: account.id, url: link, expires_at: expires }
    await page.route('**/api/v1/admin/users', (route) =>
      route.fulfill({
        json: {
          users: [account],
          invites: [{ id: account.id, email, created_at: expires, expires_at: expires }],
        },
      }),
    )
    await page.route('**/api/v1/admin/invites', (route) =>
      route.fulfill({ status: 201, json: issued }),
    )
    await page.route('**/api/v1/admin/users/*/reset-link', (route) =>
      route.fulfill({ status: 201, json: issued }),
    )
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/admin/users')

    await page.getByLabel('Email').fill(email)
    await page.getByRole('button', { name: 'Create invite' }).click()
    await expect(page.getByLabel('Invite link')).toHaveValue(link)
    // The toast goes away by itself; it is checked with the components.
    await page.locator('[data-toast] button').click()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await page.getByRole('button', { name: `Manage ${name} (${email})` }).click()
    const dialog = page.getByRole('dialog', { name })
    await dialog.getByRole('button', { name: 'Issue reset link' }).click()
    await expect(dialog.getByLabel('Reset link')).toHaveValue(link)
    await page.locator('[data-toast] button').click()
    await expectToFit(page, width, dialog.locator('button:visible, input:visible'))
    await expectNoViolations(page, { within: 'dialog[open]' })

    await dialog.getByRole('button', { name: 'Delete account' }).click()
    const question = page.getByRole('alertdialog')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    // axe does not know that one modal dialog covers another, and leaves the contrast of the upper one unmeasured over
    // the text below. That text is inert and behind the backdrop, so it is taken out of the picture while axe looks.
    const behind = page.locator('dialog[open]:not([role="alertdialog"]) [data-dialog-box]')
    await behind.evaluate((box: HTMLElement) => (box.style.visibility = 'hidden'))
    await expectNoViolations(page, { within: '[role="alertdialog"]' })
    await behind.evaluate((box: HTMLElement) => (box.style.visibility = ''))

    // Escape answers the question only, and gives the focus back to what asked it.
    await page.keyboard.press('Escape')
    await expect(question).toBeHidden()
    await expect(dialog.getByRole('button', { name: 'Delete account' })).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('button', { name: `Manage ${name} (${email})` })).toBeFocused()
  })
}

// The pages of the providers and of the switch with what takes the most room. The answers are made up, so that nothing
// is left in the database.
for (const width of [360, 1280]) {
  test(`the providers page, its dialog and its question fit ${width} px and are accessible`, async ({
    page,
  }) => {
    const name = 'Maximiliane Alexandra Featherstonehaugh-Worthington'
    const issuer = 'https://identity.featherstonehaugh-worthington.example.com/realms/employees'
    await page.route('**/api/v1/admin/identity-providers', (route) =>
      route.fulfill({
        json: [
          {
            id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
            slug: 'a-rather-long-slug-of-forty-characters-x',
            display_name: name,
            issuer,
            client_id: 'a'.repeat(80),
            scopes: ['openid', 'email', 'profile'],
            enabled: true,
            client_secret_set: false,
            redirect_uri: `${publicURL}/auth/oidc/a-rather-long-slug-of-forty-characters-x/callback`,
          },
        ],
      }),
    )
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/admin/providers')
    await expect(page.getByRole('heading', { name })).toBeVisible()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await page.getByRole('button', { name: 'Edit', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: `Edit ${name}` })
    await dialog.getByRole('textbox', { name: 'Slug' }).fill('another-slug')
    await expect(dialog.getByText('A new slug changes the redirect address.')).toBeVisible()
    await expectToFit(page, width, dialog.locator('button:visible, input:visible'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()

    const remove = page.getByRole('button', { name: 'Delete', exact: true })
    await remove.click()
    const question = page.getByRole('alertdialog')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(remove).toBeFocused()
  })

  test(`the question about password sign-in fits ${width} px and is accessible`, async ({
    page,
  }) => {
    await page.route('**/api/v1/admin/password-sign-in', (route) =>
      route.fulfill({ json: { enabled: true, refusal: null, users_without_identity: 12345 } }),
    )
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/admin/instance')
    const off = page.getByRole('button', { name: 'Turn off password sign-in' })
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    await off.click()
    const question = page.getByRole('alertdialog')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(off).toBeFocused()
  })
}

// The libraries with a long path and name. The answers are made up, so that nothing is left in the database.
for (const width of [360, 1280]) {
  test(`the libraries page, the choice of a folder and the questions fit ${width} px and are accessible`, async ({
    page,
  }) => {
    const parent = '/srv/music/maximiliane-alexandra-featherstonehaugh-worthington'
    const folder = 'Transcriptions_of_everything_that_was_ever_played_on_twelve_strings'
    const shared = '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ab'
    const other = '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9ac'
    let accepts = false
    await page.route('**/api/v1/admin/libraries', async (route) => {
      const { id } = await (await page.request.get('/api/v1/me')).json()
      const library = {
        id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
        owner_id: id,
        shared_by: null,
        shared_at: null,
        name: folder,
        path: `${parent}/${folder}`,
        tag: null,
        accepts_files: false,
        state: 'unreachable',
        last_read_at: '2026-01-02T03:04:05Z',
        files: 1234567,
        unreadable_files: 12,
      }
      const shared_at = '2026-01-02T03:04:05Z'
      await route.fulfill({
        json: [
          { ...library, accepts_files: accepts },
          { ...library, id: shared, owner_id: null, shared_by: id, shared_at, name: 'Open tabs' },
          {
            ...library,
            id: other,
            owner_id: other,
            name: 'Private tabs',
            tag: 'Theory',
            state: 'no_tagged_books',
          },
        ],
      })
    })
    await page.route('**/api/v1/admin/library-folders*', (route) =>
      route.fulfill({
        json: new URL(route.request().url()).searchParams.has('parent')
          ? [{ name: folder, path: `${parent}/${folder}`, calibre: true }]
          : [{ name: parent, path: parent, calibre: false }],
      }),
    )
    await page.route('**/api/v1/admin/library-tags*', (route) =>
      route.fulfill({
        json: [
          { name: folder, books: 1234 },
          { name: 'Theory', books: 1 },
        ],
      }),
    )
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/admin/libraries')
    await expect(page.getByRole('heading', { name: folder })).toBeVisible()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    // By keyboard alone, from the folders that are open to the form.
    const connect = page.getByRole('button', { name: 'Connect a folder' })
    await connect.press('Enter')
    const dialog = page.getByRole('dialog', { name: 'Connect a folder' })
    await dialog.getByRole('button', { name: 'Open' }).press('Enter')
    await expect(dialog.getByRole('heading', { name: `Folders in ${parent}` })).toBeFocused()
    await expectToFit(page, width, dialog.locator('button:visible'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    for (const button of ['Up one level', 'Open', 'Choose']) {
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('button', { name: button })).toBeFocused()
    }
    await page.keyboard.press('Enter')
    await expect(dialog.getByRole('textbox', { name: 'Name' })).toBeFocused()
    await expect(dialog.getByRole('combobox', { name: 'Tag of the books' })).toBeVisible()
    await expectToFit(page, width, dialog.locator('button:visible, input:visible, select:visible'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await dialog.getByRole('button', { name: 'Choose another folder' }).press('Enter')
    await expect(dialog.getByRole('heading', { name: `Folders in ${parent}` })).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(connect).toBeFocused()

    const disconnect = page.getByRole('button', { name: 'Disconnect' }).first()
    await disconnect.click()
    const question = page.getByRole('alertdialog')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(disconnect).toBeFocused()

    const share = page.getByRole('button', { name: 'Share with everyone' })
    await expect(share).toHaveCount(1) // not for the library of another user
    await share.press('Enter')
    const box = question.getByRole('checkbox', { name: 'I have the right to share' })
    await expect(box).toBeFocused()
    await expect(box).not.toBeChecked()
    await expectToFit(page, width, question.locator('button, label'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    // Neither Enter nor the button shares anything before the box is ticked.
    await page.keyboard.press('Enter')
    await question.getByRole('button', { name: 'Share with everyone' }).press('Enter')
    await expect(question).toBeVisible()
    await box.press('Space')
    await expect(box).toBeChecked()
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(share).toBeFocused()

    const allow = page.getByRole('button', { name: 'Allow adding files' })
    await expect(allow).toHaveCount(1) // neither for a shared library nor for one of Calibre
    await allow.press('Enter')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    // Trying to write fails, then it does not, and the page says so.
    const change = '**/api/v1/admin/libraries/*'
    await page.route(change, (route) =>
      route.fulfill({
        status: 409,
        contentType: 'application/problem+json',
        json: { code: 'library_not_writable', detail: 'ToneSmith cannot write to this folder.' },
      }),
    )
    await question.getByRole('button', { name: 'Allow adding files' }).press('Enter')
    await expect(page.getByRole('main').getByRole('alert')).toContainText('cannot write')
    await expect(allow).toBeFocused()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)
    accepts = true
    await page.route(change, (route) => route.fulfill({ json: {} }))
    await allow.press('Enter')
    await question.getByRole('button', { name: 'Allow adding files' }).press('Enter')
    await expect(page.getByRole('button', { name: 'Stop adding files' })).toBeVisible()
    await expect(page.getByRole('main').getByRole('alert')).toHaveCount(0)
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)

    const unshare = page.getByRole('button', { name: 'Stop sharing' })
    await unshare.press('Enter')
    await expect(question.getByRole('combobox')).toBeFocused()
    await expectToFit(page, width, question.locator('button, select'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(unshare).toBeFocused()

    const retag = page.getByRole('button', { name: 'Change tag' })
    await expect(retag).toHaveCount(1) // only for the one of Calibre
    await retag.press('Enter')
    await expect(question.getByRole('combobox', { name: 'Tag of the books' })).toHaveValue('Theory')
    await expectToFit(page, width, question.locator('button, select'))
    await expectNoViolations(page, { within: 'dialog[open]' })
    await page.keyboard.press('Escape')
    await expect(retag).toBeFocused()
  })
}

// The label column of a description list is as wide as its longest label, which with large text leaves nothing for the
// values of a narrow window.
test('the facts of an account fit 360 px with the text of the browser at 200 %', async ({
  page,
}) => {
  const devtools = await page.context().newCDPSession(page)
  await devtools.send('Page.enable')
  await devtools.send('Page.setFontSizes', { fontSizes: { standard: 32 } })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/settings/admin/users')
  await expect(page.getByText('Last sign-in').first()).toBeVisible()
  await expect(page.locator('html')).toHaveCSS('font-size', '32px')

  await expectToFit(page, 360)
})

test.describe('signed out', () => {
  test.use({ storageState: { cookies: [], origins: [] } })

  for (const width of [360, 1280]) {
    test(`the sign-in page fits ${width} px and is accessible in both themes, also with a refusal`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 800 })
      await page.goto('/')
      await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
      await expect(page.getByRole('navigation', { name: 'Main', exact: true })).toHaveCount(0)
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)

      const menu = page.getByRole('button', { name: 'Menu' })
      await menu.click()
      await expect(page.locator('[data-menu]')).toContainText('Version')
      await expectNoViolations(page, { within: 'header' })
      await menu.click()

      await page.getByLabel('Email').fill('nobody@example.com')
      await page.getByLabel('Password').fill('not the right passphrase')
      await page.getByRole('button', { name: 'Sign in', exact: true }).click()
      await expect(page.getByRole('alert')).toHaveText('The email or password is not correct.')
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)
    })

    test(`the page of a link fits ${width} px and is accessible in both themes`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 800 })
      // The service knows no such link, and says so.
      await page.goto(`/link#${noSuchToken}`)
      await expect(page.getByRole('heading', { name: 'This link cannot be used' })).toBeVisible()
      await expect(page).toHaveURL(`${publicURL}/link`)
      expect(await page.evaluate(() => JSON.stringify(history.state))).not.toContain(noSuchToken)
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)

      // The run has no open link to spare, so the answers about one are made up.
      await page.route('**/api/v1/links/inspect', (route) =>
        route.fulfill({
          json: {
            id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
            purpose: 'setup',
            email: 'a.rather.long.address.of.an.administrator@example.com',
            expires_at: '2027-01-01T00:00:00Z',
          },
        }),
      )
      await page.route('**/api/v1/links/complete', (route) =>
        route.fulfill({
          status: 422,
          contentType: 'application/problem+json',
          json: { code: 'weak_password', detail: 'The password is too common; choose another.' },
        }),
      )
      // A second link in the same tab: only the fragment changes.
      await page.goto(`/link#${'B'.repeat(43)}`)
      await expect(page.getByRole('heading', { name: 'Set up your account' })).toBeVisible()
      await expect(page).toHaveURL(`${publicURL}/link`)
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)

      await page.getByRole('button', { name: 'Create account' }).click()
      await expect(page.getByLabel('Password')).toHaveAttribute('aria-invalid', 'true')
      await expectToFit(page, width, fieldsAndButtons(page))
      await expectNoViolations(page)
    })
  }

  // What a visitor can be shown besides these, with what takes the most room: an identity provider with a long name.
  // The answers are made up, as the run has no provider and no open link to spare.
  const provider = {
    slug: 'example',
    display_name: 'Maximiliane Alexandra Featherstonehaugh-Worthington Single Sign-On',
  }
  const visitorScreens = [
    {
      name: 'the sign-in page with providers, passkeys and a failed sign-in at a provider',
      path: '/sign-in?error=sign_in_refused',
      heading: 'Sign in',
      passwordSignIn: true,
    },
    {
      name: 'the sign-in page while password sign-in is off',
      path: '/sign-in',
      heading: 'Sign in',
      passwordSignIn: false,
    },
    {
      name: 'an invite link that offers a provider',
      path: `/link#${noSuchToken}`,
      heading: 'Set up your account',
      passwordSignIn: true,
      purpose: 'invite',
    },
    {
      name: 'a reset link while password sign-in is off',
      path: `/link#${noSuchToken}`,
      heading: 'Password sign-in is off',
      passwordSignIn: false,
      purpose: 'reset',
    },
  ]

  for (const { name, path, heading, passwordSignIn, purpose } of visitorScreens) {
    for (const width of [360, 1280]) {
      test(`${name} fits ${width} px and is accessible in both themes`, async ({ page }) => {
        await page.route('**/api/v1/auth/options', (route) =>
          route.fulfill({
            json: { password_sign_in: passwordSignIn, passkeys: true, providers: [provider] },
          }),
        )
        await page.route('**/api/v1/links/inspect', (route) =>
          route.fulfill({
            json: {
              id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
              purpose,
              email: 'a.rather.long.address.of.a.person@example.com',
              expires_at: '2027-01-01T00:00:00Z',
            },
          }),
        )
        await page.setViewportSize({ width, height: 800 })
        await page.goto(path)
        await expect(page.getByRole('heading', { name: heading, exact: true })).toBeVisible()
        if (purpose !== 'reset') {
          await expect(page.getByRole('link', { name: provider.display_name })).toBeVisible()
        }
        await expectToFit(page, width, fieldsAndButtons(page))
        await expectNoViolations(page)
      })
    }
  }

  test('a page leads to the sign-in page, to return to afterwards', async ({ page }) => {
    await page.goto('/no/such/page')
    await expect(page).toHaveURL(`${publicURL}/sign-in?redirect=/no/such/page`)
  })

  test('signing in returns to the page asked for, with its query and fragment', async ({
    page,
  }) => {
    // The query and the fragment tell the page that was asked for from the fallback.
    await page.goto('/library?q=setup#top')
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()

    await page.getByLabel('Email').fill(administrators().shared)
    await page.getByLabel('Password').fill(adminPassword)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()

    await expect(page.getByRole('heading', { name: 'Library', exact: true })).toBeVisible()
    await expect(page).toHaveURL(`${publicURL}/library?q=setup#top`)
  })
})

// The events are those of the run so far, the first of them the setup link that global-setup.ts asked for.
for (const width of [360, 1280]) {
  test(`the security events are listed at ${width} px, in a table that the keyboard reaches`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 })
    await page.goto('/settings/admin/security-events')

    const table = page.getByRole('region', { name: 'Security events table' })
    await expect(table).toContainText('Sign-in succeeded')
    await table.focus()
    await expect(table).toBeFocused()
    await expectToFit(page, width, fieldsAndButtons(page))
    await expectNoViolations(page)
  })
}

// The background of the two themes as it is painted, and the key under which a choice is stored.
const lightBackground = 'rgb(255, 255, 255)'
const darkBackground = 'rgb(22, 24, 28)'
const themeKey = 'tonesmith.theme'

test('System follows the device while the page is open, a choice from the menu does not and is remembered', async ({
  page,
}) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/')
  const root = page.locator('html')
  await expect(page.getByRole('button', { name: account })).toBeVisible()
  await expect(root).toHaveCSS('background-color', lightBackground)
  await page.emulateMedia({ colorScheme: 'dark' })
  await expect(root).toHaveCSS('background-color', darkBackground)
  await page.emulateMedia({ colorScheme: 'light' })
  await expect(root).toHaveCSS('background-color', lightBackground)

  await page.getByRole('button', { name: account }).click()
  await page.getByRole('radio', { name: 'Dark' }).check()
  await expect(root).toHaveCSS('background-color', darkBackground)
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.emulateMedia({ colorScheme: 'light' })
  await expect(root).toHaveCSS('background-color', darkBackground)

  await page.reload()
  await expect(page.getByRole('button', { name: account })).toBeVisible()
  await expect(root).toHaveCSS('background-color', darkBackground)
})

// The values are written out: they are what browsers hold already.
for (const { stored, device, background } of [
  { stored: 'light', device: 'dark', background: lightBackground },
  { stored: 'dark', device: 'light', background: darkBackground },
] as const) {
  test(`a stored choice of ${stored} holds on a ${device} device, also after a reload`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: device })
    await page.goto('/')
    await page.evaluate(([key, value]) => localStorage.setItem(key!, value!), [themeKey, stored])

    for (let load = 0; load < 2; load++) {
      await page.reload()
      await expect(page.getByRole('button', { name: account })).toBeVisible()
      await expect(page.locator('html')).toHaveCSS('background-color', background)
    }
  })
}

// The colour of a point near the lower left corner of a screenshot, where a page has nothing but its background.
async function cornerColour(decoder: Page, png: string) {
  return decoder.evaluate(async (data) => {
    const bytes = Uint8Array.from(atob(data), (character) => character.charCodeAt(0))
    const bitmap = await createImageBitmap(new Blob([bytes], { type: 'image/png' }))
    const context = new OffscreenCanvas(bitmap.width, bitmap.height).getContext('2d')!
    context.drawImage(bitmap, 0, 0)
    return `rgb(${context
      .getImageData(4, bitmap.height - 4, 1, 1)
      .data.slice(0, 3)
      .join(', ')})`
  }, png)
}

// Every frame that the browser paints during the load is recorded. A browser shows white where it has painted nothing,
// and records no paint entry for a white background, so its own colour is made magenta: a white frame is then one that
// the page painted.
for (const [slow, files] of [
  ['script', '**/*.js'],
  ['stylesheet', '**/assets/*.css'],
] as const) {
  test(`with dark stored on a light device, a late ${slow} lets no light frame be painted`, async ({
    page,
    context,
  }) => {
    await page.emulateMedia({ colorScheme: 'light' })
    await page.addInitScript((key) => localStorage.setItem(key, 'dark'), themeKey)
    let delayed = 0
    await page.route(files, async (route) => {
      delayed++
      await new Promise((resolve) => setTimeout(resolve, 1500))
      await route.continue()
    })
    const browser = await context.newCDPSession(page)
    await browser.send('Emulation.setDefaultBackgroundColorOverride', {
      color: { r: 255, g: 0, b: 255 },
    })
    const frames: string[] = []
    browser.on('Page.screencastFrame', ({ data, sessionId }) => {
      frames.push(data)
      // The last frame may be answered after the test has closed the page.
      browser.send('Page.screencastFrameAck', { sessionId }).catch(() => {})
    })
    await browser.send('Page.startScreencast', { format: 'png' })
    const decoder = await context.newPage()
    const colours = () => Promise.all(frames.map((frame) => cornerColour(decoder, frame)))
    await page.bringToFront()
    // The blank page before the load may still be painted white: the load starts once it is magenta.
    await expect.poll(async () => (await colours()).at(-1)).toBe('rgb(255, 0, 255)')
    frames.length = 0

    await page.goto('/')
    await expect(page.getByRole('button', { name: account })).toBeVisible()

    await expect.poll(async () => (await colours()).at(-1)).toBe(darkBackground)
    expect(await colours()).not.toContain(lightBackground)
    expect(delayed).toBeGreaterThan(0)
  })
}

test('closes the menu with Escape and when the keyboard focus leaves it', async ({ page }) => {
  await page.goto('/')
  const button = page.getByRole('button', { name: account })
  const menu = page.locator('[data-menu]')

  await button.press('Enter')
  await expect(menu).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(menu).toBeHidden()
  await expect(button).toBeFocused()

  await button.press('Enter')
  await expect(menu).toBeVisible()
  await page.getByRole('link', { name: 'ToneSmith' }).focus()
  await expect(menu).toBeHidden()
})

test('serves the icons and the manifest with their types, which the page may load', async ({
  page,
  context,
}) => {
  // A cookie to look for in the request of the manifest, as a login in front of the service would set one.
  await context.addCookies([{ name: 'front_login', value: 'example', url: publicURL }])

  const favicon = await page.request.get('/favicon.ico')
  expect(favicon.status()).toBe(200)
  expect(favicon.headers()['content-type']).toBe('image/x-icon')
  expect([...(await favicon.body()).subarray(0, 4)]).toEqual([0, 0, 1, 0])
  expect((await page.request.get('/icon.svg')).headers()['content-type']).toBe('image/svg+xml')
  expect((await page.request.get('/site.webmanifest')).headers()['content-type']).toBe(
    'application/manifest+json',
  )
  // A file that does not exist is no page: an icon that is missing is a 404, not index.html.
  expect((await page.request.get('/missing-icon.png')).status()).toBe(404)

  await page.goto('/')
  const logo = page.locator('header img')
  await expect(logo).toHaveAttribute('src', '/icon.svg')
  await expect
    .poll(() => logo.evaluate((image: HTMLImageElement) => image.naturalWidth))
    .toBeGreaterThan(0)

  // The browser's own reading of the manifest, which it fetches under the policy of the page, and every icon of the
  // page and of the manifest loaded as an image.
  const session = await page.context().newCDPSession(page)
  const requested: string[] = []
  const withCookies: string[] = []
  session.on('Network.requestWillBeSent', ({ requestId, request }) => {
    if (request.url.endsWith('/site.webmanifest')) requested.push(requestId)
  })
  session.on('Network.requestWillBeSentExtraInfo', ({ requestId, headers }) => {
    if ('Cookie' in headers) withCookies.push(requestId)
  })
  await session.send('Network.enable')
  const manifest = (await session.send('Page.getAppManifest')) as {
    errors: unknown[]
    url?: string
  }
  expect(manifest.url).toBe(`${publicURL}/site.webmanifest`)
  expect(manifest.errors).toEqual([])
  // It is fetched with cookies: a login in front of the service, such as Cloudflare Access, asks for its own.
  expect(requested).toHaveLength(1)
  await expect.poll(() => withCookies).toContain(requested[0])
  const loaded = await page.evaluate(async () => {
    const sources = [
      ...document.querySelectorAll<HTMLLinkElement>(
        'link[rel~="icon"], link[rel="apple-touch-icon"]',
      ),
    ].map((link) => link.href)
    const description = await (await fetch('/site.webmanifest')).json()
    sources.push(...description.icons.map((icon: { src: string }) => icon.src))

    return Promise.all(
      sources.map(
        (source) =>
          new Promise<string>((resolve) => {
            const image = new Image()
            image.onload = () => resolve(`${source}: loaded`)
            image.onerror = () => resolve(`${source}: failed`)
            image.src = source
          }),
      ),
    )
  })
  expect(loaded.filter((line) => !line.endsWith('loaded'))).toEqual([])
  // Three links of the page and three icons of the manifest.
  expect(loaded).toHaveLength(6)
})
