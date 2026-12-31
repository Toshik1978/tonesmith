import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { request } from 'node:http'
import { dirname, join } from 'node:path'

import { type BrowserContext, expect, type Page, type Request, test } from '@playwright/test'

import { archive, connectFolder, inFolder, readAgain } from './helpers'
import { environment, joined } from './signUp'

// What a user has for their songs, and the files that they add, against the service. library.spec.ts finds, opens, plays
// and downloads songs, follows links and search sites, and makes songs from the side of the Library. Here a user puts a
// song together, adds files to it, and keeps all of it over a reading. The tests build on each other. `page` is the
// administrator, who connects the folder of the user and is, as any other user, not to see a song of theirs.
test.describe.configure({ mode: 'serial' })
test.use({ storageState: environment('TONESMITH_E2E_SESSION') })

const root = environment('TONESMITH_LIBRARY_ROOTS')
const user = {
  email: 'sam@example.com',
  name: 'Sam Player',
  password: 'passphrase of the user who puts songs together',
}
const longRoad = 'sam/Songs/The Placeholders/Long Road'
const files = [
  'sam/Songs/The Placeholders/Blue Door.gp',
  `${longRoad}/lead.gp`,
  `${longRoad}/without guitar.mp3`,
  'sam/Songs/Old Riff.gp',
  'sam/Exercises/Warm-up.gp',
  'sam/Books/Jane Example - Six Strings/Six Strings.pdf',
]

// The folder of the user, without the times of its folders: those change when a file is added.
const onTheDisk = () =>
  Object.fromEntries(
    Object.entries(inFolder(root)).map(([name, what]) => [
      name,
      what.endsWith(' ') ? 'folder' : what,
    ]),
  )
let left = onTheDisk()

// expectAdded is 004/SC-006: every file that was there is what it was, and nothing is new but these files and folders.
function expectAdded(added: Record<string, Buffer | 'folder'> = {}) {
  const now = onTheDisk()
  const before = { ...now }
  for (const [name, content] of Object.entries(added)) {
    if (content === 'folder') {
      expect(now[name], name).toBe('folder')
    } else {
      expect(readFileSync(join(root, name)).equals(content), name).toBe(true)
    }
    delete before[name]
  }
  expect(before, 'the service changed what was in the folder').toEqual(left)
  left = now
}

// onDisk changes something in the folder, as its owner does.
function onDisk(change: () => void) {
  expectAdded()
  change()
  left = onTheDisk()
}

let context: BrowserContext
let player: Page

const press = (name: string | RegExp) =>
  player.getByRole('button', { name, exact: true }).press('Enter')
const heading = (name: string) => player.getByRole('heading', { name, level: 2, exact: true })
const songs = () => player.getByRole('list', { name: 'All songs' }).locator('[data-title]')
const things = () => player.getByRole('list', { name: 'What you have' }).locator('[data-thing]')
const thing = (name: string) => things().filter({ hasText: name })

async function openSong(title: string) {
  await player.goto('/')
  await player
    .getByRole('list', { name: 'All songs' })
    .getByRole('link', { name: title, exact: true })
    .click()
  await expect(heading(title)).toBeVisible()
}

test.beforeAll(async ({ browser }) => {
  onDisk(() => {
    for (const file of files) {
      mkdirSync(dirname(join(root, file)), { recursive: true })
      writeFileSync(join(root, file), `made up: ${file}`)
    }
  })
  context = await joined(browser, user)
  player = await context.newPage()
})

test.afterAll(async ({ browser }) => {
  await context?.close()
  const page = await browser.newPage({ storageState: environment('TONESMITH_E2E_SESSION') })
  await page.goto('/settings/admin/libraries')
  const answers = await page.evaluate(async (email) => {
    const found: number[] = []
    for (const { id } of await (await fetch('/api/v1/admin/libraries')).json()) {
      found.push((await fetch(`/api/v1/admin/libraries/${id}`, { method: 'DELETE' })).status)
    }
    // The songs go with the account.
    const { users } = await (await fetch('/api/v1/admin/users')).json()
    for (const { id } of users.filter((one: { email: string }) => one.email === email)) {
      found.push((await fetch(`/api/v1/admin/users/${id}`, { method: 'DELETE' })).status)
    }

    return found
  }, user.email)
  expect.soft(answers.filter((status) => status !== 204)).toEqual([])
  await page.close()
  onDisk(() => rmSync(join(root, 'sam'), { recursive: true, force: true }))
})

test('what lies below Songs is a song, and nothing else is', async ({ page }) => {
  await connectFolder(page, 'sam', user.name)
  await expect(async () => {
    await player.goto('/')
    await expect(songs()).toHaveText(['Blue Door', 'Long Road', 'Old Riff'], { timeout: 1000 })
  }).toPass()

  await player.getByRole('searchbox', { name: 'Search' }).fill('warm')
  await expect(player.getByRole('button', { name: 'Make it a song: Warm-up' })).toBeVisible()
  await expect(player.getByRole('list', { name: 'Matching songs' })).toHaveCount(0)
})

// 004/US3 as a whole.
test('adds files to songs, once an administrator allows it', async ({ page }) => {
  await openSong('Long Road')
  await expect(player.getByRole('button', { name: 'Add a file' })).toHaveCount(0)

  await page.goto('/settings/admin/libraries')
  await page.getByRole('button', { name: 'Allow adding files' }).click()
  const question = page.getByRole('alertdialog', { name: 'Allow adding files to sam?' })
  await expect(question).toContainText(user.name)
  await question.getByRole('button', { name: 'Allow adding files' }).click()
  await expect(page.getByRole('button', { name: 'Stop adding files' })).toBeVisible()
  expectAdded()

  // The same file twice, on the page of a song.
  const solo = Buffer.from(Array.from({ length: 100_000 }, (_, index) => index % 251))
  const dialog = player.getByRole('dialog', { name: 'Add a file' })
  await player.setViewportSize({ width: 360, height: 800 })
  await player.reload()
  for (const name of ['solo.gp', 'solo (2).gp']) {
    await press('Add a file')
    await dialog
      .getByLabel('File')
      .setInputFiles({ name: 'solo.gp', mimeType: 'application/octet-stream', buffer: solo })
    await dialog.getByRole('button', { name: 'Add file' }).click()
    await expect(dialog).toBeHidden()
    await expect(player.getByRole('link', { name: `Download ${name}` })).toBeVisible()
    expectAdded({ [`${longRoad}/${name}`]: solo })
  }

  // On the start page, a file that says whose it is.
  const score = '<Score><Title>Paper Moon</Title><Artist>The Placeholders</Artist></Score>'
  const moon = archive({ 'Content/score.gpif': `<GPIF>${score}</GPIF>` })
  await player.goto('/')
  await press('Add a file')
  await dialog
    .getByLabel('File')
    .setInputFiles({ name: 'x1.gp', mimeType: 'application/octet-stream', buffer: moon })
  await expect(dialog.getByRole('textbox', { name: 'Title' })).toHaveValue('Paper Moon')
  await expect(dialog.getByRole('textbox', { name: 'Artist' })).toHaveValue('The Placeholders')
  await dialog.getByRole('button', { name: 'Add file' }).click()
  await expect(heading('Paper Moon')).toBeVisible()
  await expect(player.getByRole('link', { name: 'Download x1.gp' })).toBeVisible()
  expectAdded({
    'sam/Songs/The Placeholders/Paper Moon': 'folder',
    'sam/Songs/The Placeholders/Paper Moon/x1.gp': moon,
  })
})

// 004/FR-019, for a file that goes in parts of at most 20 MB, one of which breaks off: what arrived of it is kept.
test('goes on with a large file after the connection broke', async () => {
  const take = Buffer.alloc(25_000_000)
  for (let at = 0; at < take.length; at += 4) {
    take.writeUInt32LE(at, at)
  }
  const posts: Request[] = []
  const note = (sent: Request) => {
    if (sent.method() === 'POST') {
      posts.push(sent)
    }
  }
  player.on('request', note)
  // The first part breaks off: 2 MB of it reach the service, and the browser loses the connection.
  await player.route(
    '**/parts?offset=0',
    async (route) => {
      const headers = await route.request().allHeaders()
      await new Promise<void>((resolve) => {
        const part = request(route.request().url(), { method: 'POST', headers })
        part.on('error', () => {})
        part.write(take.subarray(0, 2_000_000), () => {
          part.destroy()
          resolve()
        })
      })
      await route.abort('connectionreset')
    },
    { times: 1 },
  )

  await openSong('Paper Moon')
  await press('Add a file')
  const dialog = player.getByRole('dialog', { name: 'Add a file' })
  await dialog
    .getByLabel('File')
    .setInputFiles({ name: 'take.wav', mimeType: 'audio/wav', buffer: take })
  await dialog.getByRole('button', { name: 'Add file' }).click()
  await expect(dialog).toBeHidden({ timeout: 20_000 })
  await expect(thing('take.wav')).toBeVisible()
  expectAdded({ 'sam/Songs/The Placeholders/Paper Moon/take.wav': take })
  player.off('request', note)

  // After the break the page asks with empty parts, more than once when the service has not noticed the break yet.
  const offsets = posts
    .map((sent) => new URL(sent.url()))
    .filter(({ pathname }) => pathname.endsWith('/parts'))
    .map(({ searchParams }) => Number(searchParams.get('offset')))
  const arrived = Math.max(...offsets.slice(0, -1))
  expect(arrived).toBeGreaterThan(0)
  expect(arrived).toBeLessThanOrEqual(2_000_000)
  expect([offsets[0], offsets.at(-1)]).toEqual([0, arrived + 20_000_000])
  // The size of a request that was broken off is not known.
  const sizes = await Promise.all(
    posts.map(async (sent) => Number((await sent.allHeaders())['content-length'])),
  )
  expect(sizes.filter((size) => size > 1000)).toEqual([20_000_000, 5_000_000 - arrived])
})

test('puts songs together, and no reading undoes it', async ({ page }) => {
  await player.goto('/library?q=Warm-up')
  await player
    .getByRole('list', { name: 'Library' })
    .getByRole('link', { name: 'Warm-up', exact: true })
    .click()
  await press('Make it a song')
  await expect(heading('Warm-up')).toBeVisible()
  await expect(thing('Warm-up.gp')).toBeVisible()

  await openSong('Long Road')
  await press('Add from the Library')
  const adding = player.getByRole('dialog', { name: 'Add from the Library' })
  await adding.getByRole('searchbox').fill('six strings')
  await adding.getByLabel('Note').fill('page 42')
  await adding
    .getByRole('listitem')
    .filter({ hasText: 'Six Strings' })
    .getByRole('button', { name: 'Add' })
    .press('Enter')
  await expect(thing('Six Strings')).toContainText('Note: page 42')
  await press('Detach Six Strings')
  await expect(thing('Six Strings')).toHaveCount(0)
  await press('Undo')
  await expect(thing('Six Strings')).toContainText('Note: page 42')
  // What came from its folder stays away, too.
  await press('Detach without guitar.mp3')
  await expect(thing('without guitar.mp3')).toHaveCount(0)

  await openSong('Blue Door')
  await press('Correct')
  await player.getByRole('textbox', { name: 'Title' }).fill('Green Door')
  await press('Save song')
  await expect(heading('Green Door')).toBeVisible()

  await openSong('Old Riff')
  await press('Delete song')
  await player
    .getByRole('alertdialog', { name: 'Delete Old Riff?' })
    .getByRole('button', { name: 'Delete song' })
    .press('Enter')
  await expect(heading('Songs')).toBeVisible()

  const holds = async () => {
    await player.goto('/')
    await expect(songs()).toHaveText(['Green Door', 'Long Road', 'Paper Moon', 'Warm-up'])
    await openSong('Long Road')
    await expect(things()).toHaveCount(4)
    await expect(thing('Six Strings')).toContainText('Note: page 42')
    await expect(thing('without guitar.mp3')).toHaveCount(0)
  }
  await holds()
  await readAgain(page)
  await holds()
  expectAdded()
  // The file of the deleted song is still in the Library.
  await player.goto('/library?q=Old Riff')
  await expect(player.getByRole('list', { name: 'Library' })).toContainText('Old Riff')
})

test('a song follows its folder to another name, with all that it has', async ({ page }) => {
  await openSong('Long Road')
  await press('Add a link')
  const form = player.getByRole('dialog', { name: 'Add a link' })
  await form.getByLabel('Address').fill('https://tabs.example.com/long-road')
  await form.getByRole('button', { name: 'Add link' }).press('Enter')
  await expect(things()).toHaveCount(5)
  const address = player.url()

  onDisk(() => renameSync(join(root, longRoad), join(root, `${dirname(longRoad)}/Longer Road`)))
  await readAgain(page)

  await player.goto(address)
  await expect(heading('Longer Road')).toBeVisible()
  await expect(things()).toHaveCount(5)
  await expect(thing('tabs.example.com')).toBeVisible()
  await expect(thing('Six Strings')).toContainText('Note: page 42')
  await expect(thing('solo (2).gp')).toBeVisible()
  await expect(thing('without guitar.mp3')).toHaveCount(0)
})

// 004/SC-007, also for an administrator.
test('nobody else sees, finds or changes a song', async ({ page }) => {
  const path = new URL(player.url()).pathname
  await page.goto(path)
  await expect(page.getByRole('heading', { name: 'Song not found' })).toBeVisible()
  const refused = await page.evaluate(async (song) => {
    const headers = { 'Content-Type': 'application/json' }
    const changes = [
      fetch(song, { method: 'PATCH', headers, body: '{"title":"Mine","artist":""}' }),
      fetch(song, { method: 'DELETE' }),
    ]

    return Promise.all(changes.map(async (answer) => (await answer).status))
  }, `/api/v1${path}`)
  expect(refused).toEqual([404, 404])

  await page.goto('/?q=road')
  await expect(page.getByRole('heading', { name: 'Nothing found for' })).toBeVisible()
  await player.reload()
  await expect(heading('Longer Road')).toBeVisible()
})
