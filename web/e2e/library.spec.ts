import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'

import { type Browser, expect, type Locator, test, type Page } from '@playwright/test'

import {
  archive,
  connectFolder,
  expectNoViolations,
  expectToFit,
  inFolder,
  readAgain,
} from './helpers'
import { environment, joined } from './signUp'

// The Library against the service: an administrator without one connects a folder of made-up files, and finds them. The
// tests build on each other. What they connect and add is removed again, so that other specs find an empty Library.
test.describe.configure({ mode: 'serial' })
test.use({ storageState: environment('TONESMITH_E2E_SESSION') })

// The one folder that the service has open (scripts/e2e.sh).
const root = environment('TONESMITH_LIBRARY_ROOTS')
const folder = join(root, 'ada')
const book = 'Books/Jane Example - Guitar Care at Home'

// 003/SC-006: nothing that the service does changes a folder. The tests change something on the disk with onDisk alone,
// so that what is there before each change, and at the end, has to be what the change before it left.
let left = inFolder(root)
function onDisk(change: () => void) {
  expect(inFolder(root), 'the service changed a connected folder').toEqual(left)
  change()
  left = inFolder(root)
}

const paperBook = 'Kitchen Table Chords'

// A book with hundreds of tracks in its folders.
const evenings = 'Books/Nora Testwell - Twelve Evenings'
const longFolder = 'Disc_3_with_everything_that_did_not_fit_on_the_first_two_discs'
const trackName = (index: number) => `${String(index + 1).padStart(3, '0')} Etude.mp3`

// tone makes a WAV file with a quiet tone of so many seconds.
function tone(seconds: number, rate = 8000) {
  const samples = Buffer.alloc(2 * rate * seconds)
  for (let index = 0; index < rate * seconds; index++) {
    samples.writeInt16LE(Math.round(3000 * Math.sin((2 * Math.PI * 220 * index) / rate)), 2 * index)
  }
  const header = Buffer.alloc(44)
  header.write('RIFF', 0)
  header.writeUInt32LE(36 + samples.length, 4)
  header.write('WAVEfmt ', 8)
  header.writeUInt32LE(16, 16)
  header.writeUInt16LE(1, 20) // PCM
  header.writeUInt16LE(1, 22) // one channel
  header.writeUInt32LE(rate, 24)
  header.writeUInt32LE(2 * rate, 28)
  header.writeUInt16LE(2, 32)
  header.writeUInt16LE(16, 34)
  header.write('data', 36)
  header.writeUInt32LE(samples.length, 40)

  return Buffer.concat([header, samples])
}

// film has the browser record a short video of a moving square, 640 x 360.
async function film(browser: Browser) {
  const page = await browser.newPage()
  const recorded = await page.evaluate(async () => {
    const canvas = Object.assign(document.createElement('canvas'), { width: 640, height: 360 })
    const context = canvas.getContext('2d')!
    let step = 0
    const drawing = setInterval(() => {
      context.fillStyle = 'teal'
      context.fillRect(0, 0, 640, 360)
      context.fillStyle = 'white'
      context.fillRect((step += 5) % 640, 150, 60, 60)
    }, 40)
    const recorder = new MediaRecorder(canvas.captureStream(25), { mimeType: 'video/webm' })
    const parts: Blob[] = []
    recorder.ondataavailable = ({ data }) => parts.push(data)
    const stopped = new Promise((resolve) => (recorder.onstop = resolve))
    recorder.start()
    await new Promise((resolve) => setTimeout(resolve, 3000))
    recorder.stop()
    await stopped
    clearInterval(drawing)

    return [...new Uint8Array(await new Blob(parts).arrayBuffer())]
  })
  await page.close()

  return Buffer.from(recorded)
}

// A book whose tracks really play. The first is long, so that the browser does not load it whole before a jump.
const tunes = 'Books/Ida Placeholder - Little Tunes'
const contents: Record<string, Buffer> = {
  [`${tunes}/Little Tunes.pdf`]: Buffer.from('%PDF-1.4\n%%EOF\n'),
  [`${tunes}/CD/01 Long tone.wav`]: tone(1800),
  [`${tunes}/CD/02 Broken.mp3`]: Buffer.from('made up'),
  [`${tunes}/CD/03 Short tone.wav`]: tone(20),
  [`${tunes}/CD/04 Riff.gp`]: Buffer.from(Array.from({ length: 1024 }, (_, index) => index % 256)),
  'Tracks/Drill 01.wav': tone(20),
  'Songs/The Placeholders/Long Road/slow.wav': tone(20),
}

const files = [
  `${book}/Guitar Care at Home.pdf`,
  `${book}/humidity_chart_for_every_month_of_the_year_with_all_the_measurements.png`,
  'Courses/Tom Placeholder - Chords in Care/01 First steps.mp4',
  'Songs/The Placeholders/Careful Road.gp',
  'Songs/The Placeholders/Long Road/take.mp4',
  // More than the Library lists at once.
  ...Array.from(
    { length: 58 },
    (_, index) => `Tracks/Drill ${String(index + 2).padStart(2, '0')}.mp3`,
  ),
  `${evenings}/Twelve Evenings.pdf`,
  `${evenings}/List_of_all_the_etudes_with_their_tempo_and_the_page_that_they_are_on.txt`,
  ...['Disc 1', 'Disc 2'].flatMap((disc) =>
    Array.from({ length: 120 }, (_, index) => `${evenings}/${disc}/${trackName(index)}`),
  ),
  `${evenings}/Disc 1/Extras/Slow.mp3`,
  `${evenings}/${longFolder}/Fast.mp3`,
]

test.beforeAll(async ({ browser }) => {
  contents[`${tunes}/CD/00 Clip.webm`] = await film(browser)
  onDisk(() => {
    for (const file of [...files, ...Object.keys(contents)]) {
      mkdirSync(dirname(join(folder, file)), { recursive: true })
      writeFileSync(join(folder, file), contents[file] ?? 'made up')
    }
  })
})

test.afterAll(async ({ browser }) => {
  // The page disconnects it, as the request has to come from the site.
  const page = await browser.newPage({ storageState: environment('TONESMITH_E2E_SESSION') })
  // A book that was added by hand stays when a library is disconnected.
  await page.goto('/library')
  const removed = await page.evaluate(async (title) => {
    const path = '/api/v1/library/entries'
    const { results } = await (await fetch(`${path}?q=${title}&kind=book`)).json()
    const statuses: number[] = []
    for (const { entry_id } of results) {
      statuses.push((await fetch(`${path}/${entry_id}`, { method: 'DELETE' })).status)
    }

    return statuses
  }, paperBook)
  // There is none when the test that adds it did not come that far, or when the one that deletes it did.
  expect.soft(removed.filter((answer) => answer !== 204)).toEqual([])
  await page.goto('/settings/admin/libraries')
  const disconnect = page.getByRole('button', { name: 'Disconnect' })
  await expect(page.getByRole('button', { name: 'Connect a folder' })).toBeVisible()
  if ((await disconnect.count()) > 0) {
    await disconnect.click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Disconnect' }).click()
    await expect(page.getByRole('heading', { name: 'No library yet' })).toBeVisible()
  }
  await page.close()
  onDisk(() => rmSync(folder, { recursive: true, force: true }))
})

const field = (page: Page) => page.getByRole('searchbox', { name: 'Search' })
const kind = (page: Page) => page.getByRole('combobox', { name: 'Kind' })
const results = (page: Page, name = 'Library') =>
  page.getByRole('list', { name, exact: true }).getByRole('listitem')
const status = (page: Page) => page.locator('[data-found]')
// seen are the controls that show without the focus.
const seen = (page: Page) =>
  page.locator('a:visible, button:visible:not(:text-is("Go to the player")), summary:visible')
const controls = (page: Page) =>
  page.locator('a:visible, button:visible, input:visible, select:visible')

test('an administrator without a library is led to connect a folder', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'No songs yet' })).toBeVisible()
  await page.getByRole('link', { name: 'Go to the Library' }).click()
  await expect(page.getByRole('heading', { name: 'No library yet' })).toBeVisible()

  await page.getByRole('link', { name: 'Connect a folder' }).click()
  await page.getByRole('button', { name: 'Connect a folder' }).click()
  const dialog = page.getByRole('dialog', { name: 'Connect a folder' })
  await dialog.getByRole('button', { name: 'Open' }).click()
  await expect(dialog.getByRole('heading', { name: `Folders in ${root}` })).toBeVisible()
  await dialog.getByRole('button', { name: 'Choose' }).click()
  await dialog.getByRole('button', { name: 'Connect folder' }).click()
  await expect(dialog).toBeHidden()

  // The first reading starts by itself.
  await expect(async () => {
    await page.goto('/library')
    await expect(results(page)).toHaveCount(50, { timeout: 1000 })
  }).toPass()
})

test('finds by name, by person with a typing error and by the name of a file', async ({ page }) => {
  await page.goto('/library')
  await expect(results(page)).toHaveCount(50)
  await field(page).pressSequentially('care')

  await expect(status(page)).toHaveText('3 results for “care”')
  await expect(field(page)).toBeFocused()
  await expect(page).toHaveURL(/\/library\?q=care$/)

  await field(page).fill('Exmaple')
  await expect(results(page)).toHaveCount(1)
  await expect(results(page)).toContainText('Guitar Care at Home')
  await expect(results(page)).toContainText('Jane Example')

  await field(page).fill('humidity')
  await expect(results(page)).toContainText(`Found in the file ${files[1]}`)

  await page.reload()
  await expect(field(page)).toHaveValue('humidity')
  await expect(results(page)).toHaveCount(1)
})

test('the start page has the songs of the folder, and finds them and the rest', async ({
  page,
}) => {
  await page.goto('/')
  const all = page.getByRole('list', { name: 'All songs' })
  // The first list in the page, before a song was opened. A song says what it has.
  await expect(all.locator('[data-title]')).toHaveText(['Careful Road', 'Long Road'])
  await expect(all.locator('[data-kind]')).toHaveText(['Tab', 'Track', 'Video'])
  await expect(page.getByRole('heading', { name: 'Opened last' })).toHaveCount(0)

  // With a typing error, as in the Library.
  await field(page).pressSequentially('caer')
  await expect(status(page)).toHaveText('1 song and 2 results in the Library for “caer”')
  await expect(field(page)).toBeFocused()
  await expect(page).toHaveURL(/\/\?q=caer$/)
  await expect(page.getByRole('list', { name: 'Matching songs' })).toContainText('Careful Road')
  await expect(results(page, 'In the Library')).toHaveCount(2)
  await expect(page.getByRole('list', { name: 'In the Library' })).not.toContainText('Careful Road')

  await page.getByRole('link', { name: 'Careful Road' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'Careful Road' })).toBeVisible()
  await page.goBack()
  await expect(field(page)).toHaveValue('caer')
  await page.getByRole('link', { name: 'Songs', exact: true }).click()
  await expect(page.getByRole('list', { name: 'Opened last' })).toContainText('Careful Road')
})

// 004/US1 as a whole: from the start page to the tab, and to a track that plays.
test('leads from the start page to the tab and the track of a song', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/')
  await field(page).fill('careful')
  await page
    .getByRole('list', { name: 'Matching songs' })
    .getByRole('link', { name: 'Careful Road' })
    .click()
  await expect(page.getByRole('heading', { name: 'Careful Road', level: 2 })).toBeVisible()
  await expect(page.locator('[data-missing]')).toHaveText([/^Track/, /^Lesson/])
  const download = page.waitForEvent('download')
  await page.getByRole('link', { name: 'Download Careful Road.gp' }).click()
  const saved = await download
  expect(saved.suggestedFilename()).toBe('Careful Road.gp')
  expect(readFileSync(await saved.path(), 'utf8')).toBe('made up')

  await page.goto('/')
  await field(page).fill('long')
  await page
    .getByRole('list', { name: 'Matching songs' })
    .getByRole('link', { name: 'Long Road' })
    .click()
  const track = page.getByRole('button', { name: 'Play slow.wav' })
  await track.press('Enter')
  await expect.poll(() => isPlaying(page)).toBe(true)
  await expect(track).toBeFocused()
  await expect(page.locator('[data-missing]')).toHaveText([/^Tab/])
  await player(page).getByRole('button', { name: 'Close the player' }).press('Enter')
  await expect(track).toBeFocused()
})

// 004/US2 as a whole: a title that nobody has, a site to look for it, the new song and a link to it. The test answers in
// place of the sites, and ToneSmith asks them nothing (004/FR-016).
test('leads from a title that is not there to a site, a new song and its link', async ({
  page,
  context,
}) => {
  const own = new URL(environment('TONESMITH_PUBLIC_URL')).origin
  const strays: string[] = []
  page.on('request', (request) => {
    if (new URL(request.url()).origin !== own) {
      strays.push(request.url())
    }
  })
  await context.route(
    (url) => url.origin !== own,
    (route) => route.fulfill({ contentType: 'text/html', body: '<title>A made-up site</title>' }),
  )
  // opens presses the link, and says where it leads. The site learns nothing of the page.
  const opens = async (link: Locator) => {
    const opened = context.waitForEvent('page')
    await link.click()
    const site = await opened
    await expect(site).toHaveTitle('A made-up site')
    expect(await site.evaluate(() => [document.referrer, window.opener])).toEqual(['', null])
    const address = site.url()
    await site.close()

    return address
  }
  const press = (name: string) => page.getByRole('button', { name, exact: true }).click()
  const missing = page.locator('[data-missing]')
  const have = page.getByRole('list', { name: 'What you have' })

  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/')
  await field(page).fill('Paper Lanterns')
  await expect(page.getByRole('heading', { name: 'Nothing found for' })).toBeVisible()
  expect(await opens(page.getByRole('link', { name: 'Search Ultimate Guitar for' }))).toBe(
    'https://www.ultimate-guitar.com/search.php?search_type=title&value=Paper%20Lanterns',
  )

  await press('New song')
  await expect(page.getByLabel('Title')).toHaveValue('Paper Lanterns')
  await page.getByLabel('Artist').fill('The Placeholders')
  await press('Add song')
  await expect(page.getByRole('heading', { name: 'Paper Lanterns', level: 2 })).toBeFocused()
  await expect(missing).toHaveText([/^Tab/, /^Track/, /^Lesson/])
  expect(
    await opens(page.getByRole('link', { name: 'Search Google for a backing track in a new tab' })),
  ).toBe('https://www.google.com/search?q=The%20Placeholders%20Paper%20Lanterns+backing%20track')

  // An address that would run a script is refused at its field.
  await press('Add a link to a tab')
  await page.getByLabel('Address').fill('javascript:alert(1)')
  await press('Add link')
  await expect(page.getByLabel('Address')).toHaveAttribute('aria-invalid', 'true')
  await expect(page.getByLabel('Address')).toBeFocused()
  await page.getByLabel('Address').fill('https://tabs.example.com/paper-lanterns')
  await press('Add link')
  await expect(have.locator('[data-thing]')).toHaveText([/^Tab\s*tabs\.example\.com/])
  await expect(missing).toHaveText([/^Track/, /^Lesson/])
  await expect(page.getByRole('heading', { name: 'Paper Lanterns', level: 2 })).toBeFocused()
  expect(await opens(page.getByRole('link', { name: 'Open tabs.example.com in a new tab' }))).toBe(
    'https://tabs.example.com/paper-lanterns',
  )

  await press('Change tabs.example.com')
  await page.getByLabel('Kind').selectOption('Lesson')
  await page.getByLabel('Name').fill('Slowly')
  await press('Save link')
  await expect(have.locator('[data-thing]')).toHaveText([/^Lesson\s*Slowly/])
  await press('Delete Slowly')
  await press('Delete link')
  await expect(have).toHaveCount(0)
  await expect(missing).toHaveCount(3)

  expect(strays, 'requests of the page to another site').toEqual([])
})

// 004/US4 from the side of the Library: a track that lies among exercises becomes a song, and a book goes to a song that
// is there, with a note, and to a new one.
test('makes a song of a track, and adds a book to songs', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/')
  await field(page).fill('Drill 05')
  await page.getByRole('button', { name: 'Make it a song: Drill 05' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'Drill 05', level: 2 })).toBeFocused()
  await expect(page.getByRole('button', { name: 'Play Drill 05.mp3' })).toBeVisible()

  await page.goto('/library?q=Guitar Care')
  await results(page).getByRole('link', { name: 'Guitar Care at Home' }).click()
  await expect(page.getByText('It is in none of your songs yet.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Make it a song' })).toHaveCount(0)
  const opener = page.getByRole('button', { name: 'Add to a song' })
  await opener.press('Enter')
  const dialog = page.getByRole('dialog', { name: 'Add to a song' })
  await page.keyboard.type('careful')
  await expect(dialog.getByRole('status')).toHaveText('1 song for “careful”')
  await dialog.getByLabel('Note').fill('page 42')
  await dialog.getByRole('button', { name: 'Add to Careful Road, The Placeholders' }).press('Enter')
  const songs = page.getByRole('list', { name: 'Songs', exact: true })
  await expect(songs.locator('[data-title]')).toHaveText(['Careful Road'])
  await expect(opener).toBeFocused()

  await opener.press('Enter')
  await expect(dialog.getByText('Has it already')).toBeVisible()
  await page.keyboard.type('Song of Care')
  await dialog.getByRole('button', { name: 'New song' }).press('Enter')
  await expect(page.getByRole('textbox', { name: 'Title' })).toHaveValue('Song of Care')
  await page.keyboard.press('Enter')
  await expect(songs.locator('[data-title]')).toHaveText(['Careful Road', 'Song of Care'])

  await songs.getByRole('link', { name: 'Careful Road' }).click()
  await expect(page.getByText('Note: page 42')).toBeVisible()
})

test('narrows to one kind, and goes back', async ({ page }) => {
  await page.goto('/library?q=care')
  await expect(results(page)).toHaveCount(3)

  await kind(page).focus()
  await kind(page).selectOption('Tabs')
  await expect(status(page)).toHaveText('1 tab for “care”')
  await expect(results(page)).toContainText('Careful Road')
  await expect(kind(page)).toBeFocused()

  await page.goBack()
  await expect(results(page)).toHaveCount(3)
  await expect(kind(page)).toHaveValue('')

  await page.goto('/library?q=care&kind=track')
  await expect(page.getByRole('heading', { name: 'No tracks found for “care”' })).toBeVisible()
  await page.getByRole('button', { name: 'Search all kinds' }).press('Enter')
  await expect(results(page)).toHaveCount(3)
  await expect(kind(page)).toBeFocused()
})

test('shows more by keyboard, and goes on at the first of them', async ({ page }) => {
  await page.goto('/library?kind=track')
  await expect(status(page)).toHaveText('The first 50 tracks')

  await page.getByRole('button', { name: 'Show more' }).press('Enter')

  await expect(status(page)).toHaveText('60 tracks')
  await expect(page.getByRole('button', { name: 'Show more' })).toHaveCount(0)
  await expect(results(page).nth(50)).toBeFocused()
  await expect(results(page).nth(50)).toBeInViewport()
})

test('adds a paper book and finds it by its description', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/library')
  await expect(results(page)).toHaveCount(50)
  await page.getByRole('button', { name: 'Add a paper book' }).press('Enter')
  const dialog = page.getByRole('dialog', { name: 'Add a paper book' })
  const title = dialog.getByRole('textbox', { name: 'Title' })
  await expect(title).toBeFocused()

  // Without a title it is refused at the field, which has the focus then.
  await dialog.getByRole('button', { name: 'Add book' }).press('Enter')
  await expect(dialog.getByText('This field is required.')).toBeVisible()
  await expect(title).toBeFocused()
  await expectToFit(page, 360, dialog.locator('button:visible, input:visible, textarea:visible'))
  await expectNoViolations(page, { within: 'dialog[open]' })

  await title.fill(paperBook)
  await dialog.getByRole('textbox', { name: 'Author' }).fill('Tom Placeholder')
  await dialog.getByRole('textbox', { name: 'Description' }).fill('Open strings\nand barres')
  await dialog.getByRole('button', { name: 'Add book' }).click()

  await expect(dialog).toBeHidden()
  await expect(page.getByText('The book is added.').first()).toBeAttached()
  await expect(page.getByRole('button', { name: 'Add a paper book' })).toBeFocused()

  await field(page).fill('barres')
  await expect(results(page)).toHaveCount(1)
  await expect(results(page)).toContainText(paperBook)
  await expect(results(page)).toContainText('Found in the description.')
})

const folders = (page: Page) => page.locator('details')
const openFolder = (page: Page) => page.locator('details[open]')

// openEvenings opens the page of the book with hundreds of tracks from the results, by keyboard.
const openEvenings = (page: Page) => openBook(page, 'Twelve Evenings')

async function openBook(page: Page, title: string) {
  await page.goto(`/library?q=${title}`)
  await page.getByRole('link', { name: title }).press('Enter')
  await expect(page).toHaveURL(/\/library\/entries\/[0-9a-f-]{36}$/)
  await expect(page.getByRole('heading', { name: title, level: 2 })).toBeVisible()
}

test('opens a book, whose folders open one at a time', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await openEvenings(page)

  await expect(page.getByRole('list', { name: 'How to read it' })).toContainText(
    'Twelve Evenings.pdf',
  )
  await expect(folders(page).locator('summary')).toHaveText([
    /^Disc 1\s*120 files$/,
    /^Disc 1\/Extras\s*1 file$/,
    /^Disc 2\s*120 files$/,
    new RegExp(`^${longFolder}\\s*1 file$`),
  ])
  await expect(openFolder(page)).toHaveCount(0)

  await folders(page).nth(0).locator('summary').press('Enter')
  await expect(openFolder(page).getByText(trackName(0))).toBeVisible()

  // From the end of one long folder to the next: what was pressed stays in sight when the one above it closes.
  const next = folders(page).nth(2).locator('summary')
  await next.click()
  await expect(openFolder(page)).toHaveCount(1)
  await expect(openFolder(page)).toContainText('Disc 2')
  await expect(next).toBeInViewport()
})

test('says that the user owns a book on paper as well', async ({ page }) => {
  await openEvenings(page)
  const box = page.getByRole('checkbox', { name: 'I own a paper copy' })
  const reading = page.getByRole('list', { name: 'How to read it' })
  await expect(reading).not.toContainText('On paper')

  await box.press('Space')
  await expect(reading).toContainText('On paper')
  await expect(box).toBeFocused()

  await page.reload()
  await expect(box).toBeChecked()
  await box.press('Space')
  await expect(reading).not.toContainText('On paper')
  await expect(box).not.toBeChecked()
})

test('changes a paper book and deletes it', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/library?q=barres')
  await page.getByRole('link', { name: paperBook }).click()
  await expect(page.getByRole('heading', { name: paperBook })).toBeVisible()
  await expect(page.getByRole('checkbox')).toHaveCount(0)
  await expectToFit(page, 360, controls(page))
  await expectNoViolations(page)

  const change = page.getByRole('button', { name: 'Change' })
  await change.press('Enter')
  const dialog = page.getByRole('dialog', { name: `Change ${paperBook}` })
  await dialog.getByRole('textbox', { name: 'Author' }).fill('Nora Testwell')
  await dialog.getByRole('button', { name: 'Save book' }).press('Enter')
  await expect(dialog).toBeHidden()
  await expect(change).toBeFocused()
  await expect(page.locator('main')).toContainText('Nora Testwell')

  await page.getByRole('button', { name: 'Delete' }).press('Enter')
  const question = page.getByRole('alertdialog', { name: `Delete ${paperBook}?` })
  await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
  await expectNoViolations(page, { within: 'dialog[open]' })
  await question.getByRole('button', { name: 'Delete this book' }).click()
  await expect(page).toHaveURL(/\/library$/)
  await expect(page.getByText(`${paperBook} is deleted.`).first()).toBeAttached()

  await page.goto('/library?q=barres')
  await expect(page.getByRole('heading', { name: 'Nothing found for “barres”' })).toBeVisible()
})

const player = (page: Page) => page.getByRole('region', { name: 'Player' })
const audio = (page: Page) => player(page).locator('audio')
const isPlaying = (page: Page) =>
  audio(page).evaluate((element: HTMLAudioElement) => !element.paused && element.currentTime > 0)
const secondsOf = (page: Page) =>
  audio(page).evaluate((element: HTMLAudioElement) => element.currentTime)
const jumpTo = (page: Page, seconds: number) =>
  audio(page).evaluate((element: HTMLAudioElement, to) => (element.currentTime = to), seconds)
// covered says whether the player stands over some of the element.
const covered = async (page: Page, element: Locator) => {
  const [box, over] = [(await element.boundingBox())!, (await player(page).boundingBox())!]

  return box.y + box.height > over.y
}

test('plays a track, jumps in it, and goes on only when asked', async ({ page }) => {
  await openBook(page, 'Little Tunes')
  const starts: number[] = []
  page.on('request', (request) => {
    const range = /^bytes=(\d+)-/.exec(request.headers().range ?? '')
    if (range) {
      starts.push(Number(range[1]))
    }
  })
  const first = page.getByRole('button', { name: 'Play 01 Long tone.wav' })
  await first.press('Enter')

  await expect.poll(() => isPlaying(page)).toBe(true)
  await expect(first).toBeFocused()
  await expect(first).toHaveAttribute('aria-current', 'true')
  await expect(page.getByRole('listitem').filter({ hasText: 'In the player' })).toHaveCount(1)

  // To the middle, without the first half.
  await jumpTo(page, 900)
  await expect.poll(() => secondsOf(page)).toBeGreaterThan(900)
  expect(Math.max(...starts)).toBeGreaterThan(10_000_000)

  // At the end nothing else starts.
  await jumpTo(page, 1799.5)
  await expect
    .poll(() => audio(page).evaluate((element: HTMLAudioElement) => element.ended))
    .toBe(true)
  await expect(player(page)).toContainText('01 Long tone.wav')

  // The next one is broken, and says so with the download.
  await player(page).getByRole('button', { name: 'Next: 02 Broken.mp3' }).press('Enter')
  await expect(player(page).getByRole('alert')).toContainText('The browser cannot play this file')
  await expect(player(page).getByRole('link', { name: 'Download 02 Broken.mp3' })).toBeVisible()

  await player(page).getByRole('button', { name: 'Next: 03 Short tone.wav' }).press('Enter')
  await expect.poll(() => isPlaying(page)).toBe(true)
  await expect(player(page).getByRole('alert')).toHaveCount(0)
  // There is no other: the focus is on the name in the player, and goes back to the file when that closes.
  await expect(player(page).getByRole('button', { name: /^Next/ })).toHaveCount(0)
  await expect(player(page).getByText('03 Short tone.wav')).toBeFocused()
  await player(page).getByRole('button', { name: 'Close the player' }).press('Enter')
  await expect(player(page)).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Play 03 Short tone.wav' })).toBeFocused()
})

test('a video takes the place of a track that failed, or that fails later', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await openBook(page, 'Little Tunes')
  const clip = page.getByRole('button', { name: 'Play 00 Clip.webm' })
  const video = player(page).locator('video')
  const plays = () =>
    expect
      .poll(() => video.evaluate((element: HTMLVideoElement) => element.currentTime))
      .toBeGreaterThan(0.5)

  await page.getByRole('button', { name: 'Play 02 Broken.mp3' }).click()
  await expect(player(page).getByRole('alert')).toBeVisible()
  await clip.click()
  await plays()
  await expect(player(page).getByRole('alert')).toHaveCount(0)
  const box = (await video.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(360)
  expect(box.width / box.height).toBeCloseTo(16 / 9, 1)
  expect(box.height).toBeLessThanOrEqual(400)

  // A track whose failure comes only when the video plays.
  const slow = await page
    .getByRole('link', { name: 'Download 01 Long tone.wav' })
    .evaluate((link: HTMLAnchorElement) => link.href.replace('?download=true', ''))
  let answer = () => {}
  const answered = new Promise<void>((resolve) => (answer = resolve))
  const asked = page.waitForRequest(slow)
  await page.route(slow, async (route) => {
    await answered
    // The browser may have given the request up.
    await route.fulfill({ status: 404 }).catch(() => {})
  })
  await page.getByRole('button', { name: 'Play 01 Long tone.wav' }).click()
  await asked
  await clip.click()
  answer()
  await plays()
  await expect(player(page).getByRole('alert')).toHaveCount(0)
  await expect(video).toBeVisible()
})

test('opens a PDF in a new tab and downloads files byte for byte', async ({ page, context }) => {
  await openBook(page, 'Little Tunes')

  const opened = context.waitForEvent('page')
  const shown = context.waitForEvent('response', (response) => response.url().endsWith('/content'))
  await page.getByRole('link', { name: 'Open Little Tunes.pdf in a new tab' }).click()
  expect((await shown).headers()).toMatchObject({
    'content-type': 'application/pdf',
    'content-disposition': "inline; filename*=UTF-8''Little%20Tunes.pdf",
  })
  await (await opened).close()
  await expect(page.getByRole('heading', { name: 'Little Tunes', level: 2 })).toBeVisible()

  for (const name of ['04 Riff.gp', '03 Short tone.wav']) {
    const download = page.waitForEvent('download')
    await page.getByRole('link', { name: `Download ${name}` }).click()
    const saved = await download
    expect(saved.suggestedFilename()).toBe(name)
    const same = readFileSync(await saved.path()).equals(contents[`${tunes}/CD/${name}`]!)
    expect(same, name).toBe(true)
  }
})

test('says that a file is missing when it is opened or downloaded', async ({ page, context }) => {
  const sheet = join(folder, tunes, 'Little Tunes.pdf')
  const riff = join(folder, tunes, 'CD/04 Riff.gp')
  const said = page.locator('[data-toast]')
  await openBook(page, 'Little Tunes')

  // Of a file that is there the page asks for one byte, and says nothing.
  const asked = page.waitForResponse((response) => response.request().headers().range !== undefined)
  const download = page.waitForEvent('download')
  await page.getByRole('link', { name: 'Download 04 Riff.gp' }).click()
  expect((await asked).status()).toBe(206)
  expect((await asked).headers()['content-length']).toBe('1')
  await (await download).path()
  await expect(said).toHaveCount(0)

  onDisk(() => [sheet, riff].forEach((file) => renameSync(file, `${file} away`)))
  try {
    await page.getByRole('link', { name: 'Download 04 Riff.gp' }).click()
    await expect(said).toHaveCount(1)
    await expect(said).toContainText('04 Riff.gp is missing')

    const opened = context.waitForEvent('page')
    await page.getByRole('link', { name: 'Open Little Tunes.pdf in a new tab' }).click()
    await (await opened).close()
    await expect(said).toHaveCount(2)
    await expect(said.last()).toContainText('Little Tunes.pdf is missing')
    await expect(page.getByRole('heading', { name: 'Little Tunes', level: 2 })).toBeVisible()
  } finally {
    onDisk(() => [sheet, riff].forEach((file) => renameSync(`${file} away`, file)))
  }
})

test('the player hides nothing of the page, among hundreds of files', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await openEvenings(page)
  await folders(page).nth(0).locator('summary').click()
  const track = page.getByRole('button', { name: `Play ${trackName(50)}` })
  // At the bottom of the window, where the player comes over it.
  await track.evaluate((element) => element.scrollIntoView({ block: 'end' }))
  await track.focus()
  await track.press('Enter')
  await expect(player(page).getByRole('alert')).toBeVisible()
  await expect.poll(() => covered(page, track)).toBe(false)
  await expect(track).toBeInViewport()

  // The files after it come above the player when they have the focus.
  for (let press = 0; press < 12; press++) {
    await page.keyboard.press('Tab')
    expect(await covered(page, page.locator(':focus'))).toBe(false)
  }

  // Back at the file, one key leads to the player.
  await track.focus()
  await page.keyboard.press('Tab')
  await expect(page.getByRole('button', { name: 'Go to the player' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(player(page).getByText(trackName(50))).toBeFocused()

  // Another folder does not take the player away, and the end of the page is above it.
  await folders(page).nth(3).locator('summary').click()
  await expect(player(page)).toContainText(trackName(50))
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight))
  expect(await covered(page, folders(page).nth(3))).toBe(false)

  // Its own folder is shut, so the focus goes there.
  await player(page).getByRole('button', { name: 'Close the player' }).press('Enter')
  await expect(folders(page).nth(0).locator('summary')).toBeFocused()
})

test('plays a track from the results', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/library?q=drill 0')
  await page.getByRole('button', { name: 'Play Drill 01.wav' }).click()

  await expect.poll(() => isPlaying(page)).toBe(true)
  await expect(player(page).getByRole('button', { name: /^Next/ })).toHaveCount(0)
  await expectToFit(page, 360, seen(page))
  await expectNoViolations(page)

  // It goes on during another search.
  await field(page).fill('evenings')
  await expect(results(page)).toHaveCount(1)
  expect(await isPlaying(page)).toBe(true)
})

test('the player fits 360 px and is accessible in both themes', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await openBook(page, 'Little Tunes')
  await page.getByRole('button', { name: 'Play 01 Long tone.wav' }).click()
  await expect.poll(() => isPlaying(page)).toBe(true)

  await expectToFit(page, 360, seen(page))
  await expectNoViolations(page)

  // What the browser cannot play.
  await player(page).getByRole('button', { name: /^Next/ }).click()
  await expect(player(page).getByRole('alert')).toBeVisible()
  await expectToFit(page, 360, seen(page))
  await expectNoViolations(page)
})

for (const width of [360, 1280]) {
  test(`the page of a book fits ${width} px and is accessible in both themes`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await openEvenings(page)
    await folders(page).nth(2).locator('summary').click()
    await expect(openFolder(page)).toHaveCount(1)

    await expectToFit(
      page,
      width,
      // A few of the hundreds of rows, which are all alike.
      page.locator('main :is(summary, label), main li:nth-child(-n + 5) :is(a, button):visible'),
    )
    await expectNoViolations(page)
  })
}

for (const width of [360, 1280]) {
  test(`fits ${width} px and is accessible in both themes`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    for (const [query, heading] of [
      ['?q=care', ''],
      ['?q=humidity', ''],
      ['?q=zither&kind=document', 'No documents found for “zither”'],
    ] as const) {
      await page.goto(`/library${query}`)
      await expect(
        heading ? page.getByRole('heading', { name: heading }) : results(page).first(),
      ).toBeVisible()
      await expectToFit(page, width, controls(page))
      await expectNoViolations(page)
    }
  })
}

test('fits 360 px with the text of the browser at 200 %', async ({ page }) => {
  const devtools = await page.context().newCDPSession(page)
  await devtools.send('Page.enable')
  await devtools.send('Page.setFontSizes', { fontSizes: { standard: 32 } })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/library?q=humidity')
  await expect(results(page)).toHaveCount(1)
  await expect(page.locator('html')).toHaveCSS('font-size', '32px')

  await expectToFit(page, 360, controls(page))

  await openEvenings(page)
  await folders(page).nth(3).locator('summary').click()
  await expectToFit(page, 360, page.locator('summary:visible, label:visible'))
  // The player leaves half of what the window shows to the page.
  await openBook(page, 'Little Tunes')
  await page.getByRole('button', { name: 'Play 01 Long tone.wav' }).click()
  await expect.poll(() => isPlaying(page)).toBe(true)
  await expectToFit(page, 360, seen(page))
  expect((await player(page).boundingBox())!.height).toBeLessThan(400)
  // Neither a low window nor a failure makes it take all of the window, or puts its name out of reach.
  await player(page).getByRole('button', { name: /^Next/ }).click()
  await expect(player(page).getByRole('alert')).toBeVisible()
  const track = page.getByRole('button', { name: 'Play 02 Broken.mp3' })
  for (const [width, height] of [
    [360, 640],
    [740, 360],
  ] as const) {
    await page.setViewportSize({ width, height })
    await expect
      .poll(async () => (await player(page).boundingBox())!.y, `${width} x ${height}`)
      .toBeGreaterThanOrEqual(150)
    await page.getByRole('heading', { level: 2 }).focus()
    await track.focus()
    expect(await covered(page, track), `${width} x ${height}`).toBe(false)
    for (const control of [
      player(page).getByRole('link', { name: /^Download/ }),
      player(page).getByRole('button', { name: 'Close the player' }),
    ]) {
      await control.focus()
      await expect(control).toBeInViewport({ ratio: 1 })
    }
  }
})

// What the layout has no place for. It comes into the folder only for the tests of sorting, the last ones.
const unfiled = [
  'Bell Book/Bell Book.pdf',
  'Bell Book/Bells.mp3',
  'Bell Disc/01 Ring.mp3',
  'Bell Lessons/01 First ring.mp4',
  'Bell Takes/01 Bell take.mp3',
  'Bell Takes/02 Bell take.mp3',
  'Bell notes.txt',
]
const items = (page: Page) =>
  page.getByRole('list', { name: 'To sort', exact: true }).getByRole('listitem')
const decisions = (page: Page) =>
  page.getByRole('list', { name: 'What was decided' }).getByRole('listitem')
const itemOf = (page: Page, name: string) => items(page).filter({ hasText: name })
const toSortLink = (page: Page) =>
  page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^To sort/ })
const sortDialog = (page: Page, name: string) => page.getByRole('dialog', { name: `Sort ${name}` })

async function openSort(page: Page, name: string, choice: string) {
  await itemOf(page, name).getByRole('button', { name: 'Sort' }).press('Enter')
  await sortDialog(page, name).getByRole('radio', { name: choice }).check()
}

async function save(page: Page, name: string, said: string) {
  await sortDialog(page, name).getByRole('button', { name: 'Save' }).press('Enter')
  await expect(sortDialog(page, name)).toBeHidden()
  await expect(page.getByText(said).first()).toBeAttached()
  await expect(itemOf(page, name)).toHaveCount(0)
}

test('sorts by hand what the layout has no place for', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/library/to-sort')
  await expect(page.getByRole('heading', { name: 'Nothing to sort' })).toBeVisible()
  await expectNoViolations(page)

  onDisk(() => {
    for (const file of unfiled) {
      mkdirSync(dirname(join(folder, file)), { recursive: true })
      writeFileSync(join(folder, file), 'made up')
    }
  })
  await readAgain(page)
  await page.goto('/library/to-sort')
  await expect(items(page)).toHaveCount(5)
  await expect(toSortLink(page)).toHaveAccessibleName('To sort, 5 waiting')
  await expect(itemOf(page, 'Bell Book')).toContainText('1 track, 1 document')
  await expectToFit(page, 360, controls(page))
  await expectNoViolations(page)

  await openSort(page, 'Bell Book', 'A new book')
  await save(page, 'Bell Book', 'Bell Book is a new book.')
  await openSort(page, 'Bell Lessons', 'A new course')
  await save(page, 'Bell Lessons', 'Bell Lessons is a new course.')

  await openSort(page, 'Bell Disc', 'Belongs to a book or course')
  const dialog = sortDialog(page, 'Bell Disc')
  await dialog.getByRole('searchbox').fill('bell')
  const found = dialog.getByRole('listitem')
  await expect(found).toHaveCount(2)
  await expectToFit(page, 360, dialog.locator('button:visible, input:not([type="radio"]):visible'))
  await expectNoViolations(page, { within: 'dialog[open]' })
  await found
    .filter({ hasText: 'Bell Book' })
    .getByRole('button', { name: 'Choose' })
    .press('Enter')
  await expect(dialog.getByRole('button', { name: 'Choose another' })).toBeFocused()
  await save(page, 'Bell Disc', 'Bell Disc now belongs to Bell Book.')

  await openSort(page, 'Bell Takes', 'Keep the files as single entries')
  await save(page, 'Bell Takes', 'Bell Takes is kept as single entries.')
  await itemOf(page, 'Bell notes.txt').getByRole('button', { name: 'Sort' }).press('Enter')
  // A single file is no course.
  await expect(sortDialog(page, 'Bell notes.txt').getByRole('radio')).toHaveCount(4)
  await sortDialog(page, 'Bell notes.txt').getByRole('radio', { name: 'Leave it out' }).check()
  await save(page, 'Bell notes.txt', 'Bell notes.txt is left out.')

  await expect(page.getByRole('heading', { name: 'Nothing to sort' })).toBeVisible()
  await expect(toSortLink(page)).toHaveAccessibleName('To sort')
  await expect(decisions(page)).toHaveCount(5)
  await expectToFit(page, 360, controls(page))
  await expectNoViolations(page)

  await page.goto('/library?q=bell')
  await expect(results(page)).toHaveCount(4)
})

test('decisions stay when the folder is read again, and can be undone', async ({ page }) => {
  await readAgain(page)
  await page.goto('/library/to-sort')
  await expect(page.getByRole('heading', { name: 'Nothing to sort' })).toBeVisible()
  await expect(decisions(page)).toHaveCount(5)

  // Nothing was changed in the entries that it made, so nothing is lost with them.
  await decisions(page).filter({ hasText: 'Bell Takes' }).getByRole('button').press('Enter')
  await expect(items(page)).toHaveCount(1)
  await expect(items(page)).toContainText('Bell Takes')
  await expect(toSortLink(page)).toHaveAccessibleName('To sort, 1 waiting')

  // The book says what was joined to it, and lets it go.
  await decisions(page).getByRole('link', { name: 'Bell Book' }).first().click()
  const places = page.getByRole('list', { name: 'Where it comes from' }).getByRole('listitem')
  await expect(places).toHaveCount(2)
  await expectToFit(page, 1280, seen(page))
  await places
    .filter({ hasText: 'Bell Disc' })
    .getByRole('button', { name: 'Separate' })
    .press('Enter')
  await expect(places).toHaveCount(1)
  await expect(page.getByRole('heading', { name: 'Where it comes from' })).toBeFocused()
  await expect(toSortLink(page)).toHaveAccessibleName('To sort, 2 waiting')

  // Without its own decision there is no such book. What the user changed in it is not lost unasked.
  await page.getByRole('button', { name: 'Change' }).press('Enter')
  const form = page.getByRole('dialog', { name: 'Change Bell Book' })
  await form.getByRole('textbox', { name: 'Title' }).fill('Ringing Book')
  await form.getByRole('button', { name: 'Save' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'Ringing Book' })).toBeVisible()

  const separate = places.getByRole('button', { name: 'Separate' })
  const question = page.getByRole('alertdialog', { name: 'Lose corrections?' })
  await separate.press('Enter')
  await expect(question).toBeVisible()
  await expectNoViolations(page, { within: 'dialog[open]' })
  await question.getByRole('button', { name: 'Cancel' }).press('Enter')
  await expect(question).toBeHidden()
  await expect(separate).toBeFocused()
  await expect(page.getByRole('heading', { name: 'Ringing Book' })).toBeVisible()

  await separate.press('Enter')
  await question.getByRole('button', { name: 'Go on anyway' }).press('Enter')
  await expect(page).toHaveURL(/\/library$/)
  await expect(page.getByText('Ringing Book is no longer in the Library.').first()).toBeAttached()
  await expect(page.getByRole('heading', { name: 'Library', exact: true })).toBeFocused()
})

// 004/FR-002: what the preview says is what the start page has afterwards.
test('sorts a folder as songs, which are on the start page', async ({ page }) => {
  const bands = [
    'Chime Bands/Ann Example/Slow Chime.gp',
    'Chime Bands/Ann Example/Fast Chime/lead.gp',
    'Chime Bands/Ann Example/Fast Chime/drums.mp3',
    'Chime Bands/Bob Sample/Slow Chime.gp',
  ]
  onDisk(() => {
    for (const file of bands) {
      mkdirSync(dirname(join(folder, file)), { recursive: true })
      writeFileSync(join(folder, file), `made up for ${file}`)
    }
  })
  await readAgain(page)
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/library/to-sort')
  await itemOf(page, 'Chime Bands').getByRole('button', { name: 'Sort' }).press('Enter')
  const dialog = sortDialog(page, 'Chime Bands')
  const byArtist = dialog.getByRole('radio', { name: 'Songs by artist' })
  await expect(byArtist).toBeFocused()
  await byArtist.press('Space')

  const preview = dialog.getByRole('status')
  await expect(preview).toContainText('This makes 3 songs by 2 artists.')
  await expect(preview.getByRole('listitem')).toHaveText([
    'Fast Chime (Ann Example)',
    'Slow Chime (Ann Example)',
    'Slow Chime (Bob Sample)',
  ])
  await expect(byArtist).toBeFocused()
  const lastChoice = (await dialog.locator('label').last().boundingBox())!
  expect((await preview.boundingBox())!.y).toBeGreaterThanOrEqual(lastChoice.y + lastChoice.height)
  await expectToFit(page, 320, dialog.locator('button:visible, label:visible'))
  await expectNoViolations(page, { within: 'dialog[open]' })
  await byArtist.press('ArrowDown')
  await expect(preview).toContainText('This makes 1 song without an artist.')
  await dialog.getByRole('radio', { name: 'One song' }).press('ArrowUp')
  await expect(preview).toContainText('This makes 3 songs by 2 artists.')
  await save(page, 'Chime Bands', 'Chime Bands is sorted as songs by artist.')
  await expect(decisions(page).filter({ hasText: 'Chime Bands' })).toContainText('Songs by artist')

  const found = page.getByRole('list', { name: 'Matching songs' }).locator('[data-title]')
  await page.goto('/?q=chime')
  await expect(found).toHaveText(['Fast Chime', 'Slow Chime', 'Slow Chime'])

  // Undone, nothing of it is left for the tests that follow.
  await page.goto('/library/to-sort')
  await decisions(page).filter({ hasText: 'Chime Bands' }).getByRole('button').press('Enter')
  await expect(itemOf(page, 'Chime Bands')).toHaveCount(1)
  onDisk(() => rmSync(join(folder, 'Chime Bands'), { recursive: true }))
  await readAgain(page)
  await page.goto('/library/to-sort')
  await expect(items(page).first()).toBeVisible()
  await expect(itemOf(page, 'Chime Bands')).toHaveCount(0)
  await page.goto('/?q=chime')
  await expect(status(page)).not.toBeEmpty()
  await expect(found).toHaveCount(0)
})

// The question says it, the page of the folder has the folder that is meant, and there it is not asked.
test('asks when a folder is sorted one level too high, and leads further down', async ({
  page,
}) => {
  const first = 'Ann_Example_and_the_Orchestra_of_the_Very_Long_Made_up_Names_that_never_break'
  const tabs = 'Knell_tabs_with_a_name_that_is_as_long_as_the_names_of_folders_can_be'
  const tabOf = (title: string, artist: string) =>
    archive({
      'Content/score.gpif': `<GPIF><Score><Title>${title}</Title><Artist>${artist}</Artist></Score></GPIF>`,
    })
  onDisk(() => {
    for (const [artist, title] of [
      [first, 'Slow Knell'],
      [first, 'Fast Knell'],
      ['Bob Sample', 'Low Knell'],
    ] as const) {
      const at = join(folder, tabs, 'Bands', artist)
      mkdirSync(at, { recursive: true })
      writeFileSync(join(at, `${title}.gp`), tabOf(title, artist))
    }
  })
  await readAgain(page)
  // As at a zoom of 200 % in a small window, and on a phone.
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/library/to-sort')
  await openSort(page, tabs, 'Songs by artist')
  const dialog = sortDialog(page, tabs)
  const preview = dialog.getByRole('status')
  await expect(preview).toContainText('This makes 2 songs by 2 artists.')
  await expect(preview).toContainText(
    `The tabs say that ${first} is an artist, not a song. Are the artists one folder further down?`,
  )
  await expectToFit(page, 320, dialog.locator('button:visible, label:visible, a:visible'))
  await expectNoViolations(page, { within: 'dialog[open]' })

  const open = preview.getByRole('link', { name: `Open ${tabs}` })
  await dialog.getByRole('radio', { name: 'Songs by artist' }).focus()
  await page.keyboard.press('Tab')
  await expect(open).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('heading', { name: tabs, level: 2, exact: true })).toBeVisible()

  const bands = page.locator('[data-items]').getByRole('listitem').filter({ hasText: 'Bands' })
  await bands.getByRole('button', { name: 'Sort' }).press('Enter')
  const below = sortDialog(page, 'Bands')
  await below.getByRole('radio', { name: 'Songs by artist' }).check()
  await expect(below.getByRole('status')).toContainText('This makes 3 songs by 2 artists.')
  await expect(below.getByRole('status')).not.toContainText('further down')
  await expect(below.getByRole('status').getByRole('link')).toHaveCount(0)
  await save(page, 'Bands', 'Bands is sorted as songs by artist.')
  await expect(bands).toContainText('Songs by artist')

  // Nothing of it is left for the tests that follow.
  await page.goto('/library/to-sort')
  const decided = decisions(page).filter({ hasText: tabs })
  await decided.getByRole('button', { name: 'Undo' }).press('Enter')
  await expect(decided).toHaveCount(0)
  onDisk(() => rmSync(join(folder, tabs), { recursive: true }))
  await readAgain(page)
  await page.goto('/library/to-sort')
  await expect(items(page).first()).toBeVisible()
  await expect(itemOf(page, tabs)).toHaveCount(0)
})

// 003/FR-016, 004/FR-002: a folder of tabs is single entries, but for a folder of songs by artist and a pack for one song.
test('opens a folder and sorts what is in it differently', async ({ page }) => {
  const pack = 'Gong Pack #1 & more + 50%?'
  const tabs = [
    'Tabs/Bands/Ann Example/Slow Gong.gp',
    'Tabs/Bands/Bob Sample/Fast Gong/lead.gp',
    'Tabs/Bands/Bob Sample/Fast Gong/drums.mp3',
    `Tabs/${pack}/gong lead.gp`,
    `Tabs/${pack}/gong rhythm.gp`,
    'Tabs/Gong drill 10.gp',
    'Tabs/Gong drill 9.gp',
  ]
  onDisk(() => {
    for (const file of tabs) {
      mkdirSync(dirname(join(folder, file)), { recursive: true })
      writeFileSync(join(folder, file), `made up for ${file}`)
    }
  })
  await readAgain(page)
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/library/to-sort')
  await openSort(page, 'Tabs', 'Keep the files as single entries')
  await save(page, 'Tabs', 'Tabs is kept as single entries.')

  const decided = (path: string) =>
    decisions(page).filter({ has: page.locator('[data-path]').getByText(path, { exact: true }) })
  const heading = (name: string) => page.getByRole('heading', { name, level: 2, exact: true })
  const parts = page.locator('[data-items]').getByRole('listitem')
  const part = (name: string) =>
    parts.filter({ has: page.locator('[data-name]').getByText(name, { exact: true }) })
  await decided('Tabs').getByRole('link', { name: 'Open' }).press('Enter')
  await expect(heading('Tabs')).toBeVisible()
  await expect(parts.locator('[data-name]')).toHaveText([
    'Bands',
    pack,
    'Gong drill 9.gp',
    'Gong drill 10.gp',
  ])
  await expect(part('Bands')).toContainText('Single entries, as the folder Tabs')
  await expect(part('Bands').getByRole('button', { name: 'Sort' })).toHaveAccessibleDescription(
    'Bands',
  )
  await expect(part(pack).getByRole('link', { name: 'Open' })).toHaveAccessibleDescription(pack)
  await expectToFit(page, 320, controls(page))
  await expectNoViolations(page)

  const sortPart = async (name: string, choice: string, said: string) => {
    await part(name).getByRole('button', { name: 'Sort' }).press('Enter')
    await sortDialog(page, name).getByRole('radio', { name: choice }).check()
    await save(page, name, said)
    await expect(heading('Tabs')).toBeFocused()
  }
  await sortPart('Bands', 'Songs by artist', 'Bands is sorted as songs by artist.')
  await sortPart(pack, 'One song', `${pack} is one song.`)
  await expect(part('Bands')).toContainText('Songs by artist')
  await expect(part(pack)).toContainText('One song')
  await expect(part('Gong drill 9.gp')).toContainText('Single entry, as the folder Tabs')
  // The folder says both of itself: what it is, and that it holds something else.
  await expect(page.locator('[data-self]')).toHaveText(/^\s*Single entries\s+Sorted in parts\s*$/)
  await expectToFit(page, 320, controls(page))
  await expectNoViolations(page)

  // The address holds any name, also after a reload, and Back leads to the folder before.
  await part(pack).getByRole('link', { name: 'Open' }).press('Enter')
  await expect(heading(pack)).toBeFocused()
  await page.reload()
  await expect(heading(pack)).toBeVisible()
  await expect(parts).toHaveCount(2)
  await expect(parts.first()).toContainText(`One song, as the folder ${pack}`)
  await expectToFit(page, 320, controls(page))
  await page.goBack()
  await expect(heading('Tabs')).toBeVisible()
  await expect(parts).toHaveCount(4)

  const songs = page.getByRole('list', { name: 'Matching songs' }).locator('[data-title]')
  await page.goto('/?q=gong')
  await expect(songs).toHaveText(['Slow Gong', 'Fast Gong', pack])
  await page.goto('/library?q=gong+drill')
  await expect(results(page)).toHaveCount(2)

  // From the page of the folder the user finds the way to Undo, which takes only the songs of Bands away.
  await page.goto('/library/to-sort')
  await decided('Tabs').getByRole('link', { name: 'Open' }).press('Enter')
  await page.getByRole('link', { name: 'What was decided' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'What was decided' })).toBeFocused()
  await decided('Tabs/Bands').getByRole('button', { name: 'Undo' }).press('Enter')
  await expect(decided('Tabs/Bands')).toHaveCount(0)
  await expectToFit(page, 320, controls(page))
  await page.goto('/?q=gong')
  await expect(songs).toHaveText([pack])
  await page.goto('/library?q=gong+drill')
  await expect(results(page)).toHaveCount(2)

  // Nothing of it is left for the tests that follow.
  await page.goto('/library/to-sort')
  for (const path of [`Tabs/${pack}`, 'Tabs']) {
    await decided(path).getByRole('button', { name: 'Undo' }).press('Enter')
    await expect(decided(path)).toHaveCount(0)
  }
  onDisk(() => rmSync(join(folder, 'Tabs'), { recursive: true }))
  await readAgain(page)
  await page.goto('/library/to-sort')
  await expect(items(page).first()).toBeVisible()
  await expect(itemOf(page, 'Tabs')).toHaveCount(0)
})

test('corrects a title, which stays, and goes back to what the files say', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await openBook(page, 'Guitar Care at Home')
  await page.getByRole('button', { name: 'Change' }).press('Enter')
  const form = page.getByRole('dialog', { name: 'Change Guitar Care at Home' })
  await form.getByRole('textbox', { name: 'Title' }).fill('Mended Care')
  await form.getByRole('button', { name: 'Save' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'Mended Care' })).toBeVisible()
  const address = page.url()

  await readAgain(page)
  await page.goto(address)
  await expect(page.getByRole('heading', { name: 'Mended Care' })).toBeVisible()
  await page.getByRole('button', { name: 'Change' }).press('Enter')
  const again = page.getByRole('dialog', { name: 'Change Mended Care' })
  await expect(again).toContainText('The files say: Guitar Care at Home')
  await expectToFit(
    page,
    360,
    again.locator('button:visible, input:visible, select:visible, textarea:visible'),
  )
  await expectNoViolations(page, { within: 'dialog[open]' })
  await again.getByRole('button', { name: 'Use this' }).press('Enter')
  await expect(again.getByRole('textbox', { name: 'Title' })).toBeFocused()
  await again.getByRole('button', { name: 'Save' }).press('Enter')
  await expect(page.getByRole('heading', { name: 'Guitar Care at Home' })).toBeVisible()
})

test('says what is missing, and removes an entry whose files are gone', async ({ page }) => {
  const song = 'Songs/The Placeholders/Careful Road.gp'
  const sheet = 'humidity_chart_for_every_month_of_the_year_with_all_the_measurements.png'
  onDisk(() => {
    rmSync(join(folder, song))
    rmSync(join(folder, book, sheet))
  })
  await readAgain(page)
  const row = results(page).filter({ hasText: 'Careful Road' })
  await expect(async () => {
    await page.goto('/library?q=careful')
    await expect(row).toContainText('Missing', { timeout: 1000 })
  }).toPass()
  await expect(row.getByRole('link')).toHaveCount(1)
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await expectToFit(page, width, controls(page))
    await expectNoViolations(page)
  }

  // A book that is there but for one file says it at that file.
  await openBook(page, 'Guitar Care at Home')
  await expect(page.getByRole('listitem').filter({ hasText: sheet })).toContainText(
    `Last at ${book}/${sheet}`,
  )
  await expect(page.getByRole('button', { name: 'Remove from the Library' })).toHaveCount(0)
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await expectToFit(page, width, seen(page))
    await expectNoViolations(page)
  }

  await page.goto('/library?q=careful')
  await row.getByRole('link').click()
  await expect(page.getByText('Its file was not found at the last good reading.')).toBeVisible()
  await expect(page.locator('[data-missing]')).toContainText(song)
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await expectToFit(page, width, seen(page))
    await expectNoViolations(page)
  }
  await page.getByRole('button', { name: 'Remove from the Library' }).press('Enter')
  const question = page.getByRole('alertdialog', { name: 'Remove Careful Road?' })
  await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
  await expectNoViolations(page, { within: 'dialog[open]' })
  await question.getByRole('button', { name: 'Remove from the Library' }).press('Enter')

  await expect(page).toHaveURL(/\/library$/)
  await expect(page.getByText('Careful Road is removed.').first()).toBeAttached()
  await expect(page.getByRole('heading', { name: 'Library', exact: true })).toBeFocused()
  await page.goto('/library?q=careful')
  await expect(status(page)).not.toBeEmpty()
  await expect(row).toHaveCount(0)
})

test('says that a folder cannot be reached, of which nothing becomes missing', async ({ page }) => {
  const note = page.getByText(/^The library .* cannot be reached at the moment\. Its last good/)
  onDisk(() => renameSync(folder, `${folder} away`))
  try {
    await readAgain(page, 'unreachable')
    await page.goto('/library?q=evenings')
    await expect(note).toHaveCount(1)
    // The path on the server is nobody's business here.
    await expect(page.locator('main')).not.toContainText(root)
    await expect(results(page).first()).toBeVisible()
    await expect(results(page).filter({ hasText: 'Missing' })).toHaveCount(0)
    for (const width of [360, 1280]) {
      await page.setViewportSize({ width, height: 800 })
      await expectToFit(page, width, controls(page))
      await expectNoViolations(page)
    }

    await openBook(page, 'Little Tunes')
    await expect(note).toHaveCount(1)
    await expect(page.locator('main')).not.toContainText('Missing')
    await page.getByRole('button', { name: 'Play 01 Long tone.wav' }).click()
    await expect(player(page).getByRole('alert')).toContainText('its folder out of reach')
    for (const width of [360, 1280]) {
      await page.setViewportSize({ width, height: 800 })
      await expectToFit(page, width, seen(page))
      await expectNoViolations(page)
    }
  } finally {
    onDisk(() => renameSync(`${folder} away`, folder))
  }

  await readAgain(page)
  await page.goto('/library?q=evenings')
  await expect(results(page).first()).toBeVisible()
  await expect(note).toHaveCount(0)
})

// 003/US6 as a whole. It files the library anew, so it comes after all that sort and correct.
test('everybody finds a shared library, and nobody any more once it is not', async ({
  page,
  browser,
}) => {
  const everyone = 'Everyone sees this change.'
  const member = await joined(browser, {
    email: 'nora@example.com',
    name: 'Nora Member',
    password: 'passphrase of the member who looks at the shared library',
  })
  const other = await member.newPage()
  try {
    await other.goto('/library?q=tunes')
    await expect(status(other)).not.toBeEmpty()
    await expect(results(other)).toHaveCount(0)

    await page.goto('/settings/admin/libraries')
    await page.getByRole('button', { name: 'Share with everyone' }).click()
    const question = page.getByRole('alertdialog')
    await question.getByRole('checkbox').check()
    await question.getByRole('button', { name: 'Share with everyone' }).click()
    await expect(page.getByText(/is shared with everyone\.$/).first()).toBeAttached()

    // The other user finds it, marked, and opens it, with nothing to change and nothing to sort.
    await other.reload()
    await expect(results(other)).toHaveCount(1)
    await expect(results(other).getByText('Shared', { exact: true })).toBeVisible()
    for (const width of [360, 1280]) {
      await other.setViewportSize({ width, height: 800 })
      await expectToFit(other, width, controls(other))
      await expectNoViolations(other)
    }
    await results(other).getByRole('link', { name: 'Little Tunes' }).click()
    await expect(other.getByRole('heading', { name: 'Little Tunes', exact: true })).toBeVisible()
    await expect(other.getByRole('button', { name: 'Change' })).toHaveCount(0)
    await expect(other.getByRole('checkbox')).toHaveCount(0)
    await expect(other.getByRole('heading', { name: 'Where it comes from' })).toHaveCount(0)
    for (const width of [360, 1280]) {
      await other.setViewportSize({ width, height: 800 })
      await expectToFit(other, width, seen(other))
      await expectNoViolations(other)
    }
    const refused = await other.evaluate(async () => {
      const id = location.pathname.split('/').at(-1)
      const answer = await fetch(`/api/v1/library/entries/${id}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title: 'Mine' }),
      })

      return answer.status
    })
    expect(refused).toBe(403)
    await expect(toSortLink(other)).toHaveAccessibleName('To sort')

    // An administrator corrects and sorts it, and is told for whom.
    await page.goto('/library/to-sort')
    await expect(itemOf(page, 'Bell Disc').getByText('Shared', { exact: true })).toBeVisible()
    await openSort(page, 'Bell Disc', 'Belongs to a book or course')
    const sorting = sortDialog(page, 'Bell Disc')
    await expect(sorting.getByText(everyone)).toHaveCount(1)
    await sorting.getByRole('searchbox').fill('tunes')
    await expect(sorting.getByRole('listitem')).toHaveCount(1)
    await sorting.getByRole('button', { name: 'Choose' }).press('Enter')
    await save(page, 'Bell Disc', 'Bell Disc now belongs to Little Tunes.')
    await openBook(page, 'Little Tunes')
    await page.getByRole('button', { name: 'Change' }).press('Enter')
    const form = page.getByRole('dialog', { name: 'Change Little Tunes' })
    await expect(form.getByText(everyone)).toHaveCount(1)
    await expectNoViolations(page, { within: 'dialog[open]' })
    await form.getByRole('textbox', { name: 'Title' }).fill('Tiny Tunes')
    await form.getByRole('button', { name: 'Save' }).press('Enter')
    await expect(page.getByRole('heading', { name: 'Tiny Tunes' })).toBeVisible()

    await other.reload()
    await expect(other.getByRole('heading', { name: 'Tiny Tunes' })).toBeVisible()
    // With the disc it has two folders, of which none is open from the start.
    await folders(other).filter({ hasText: 'CD' }).locator('summary').click()
    await other.getByRole('button', { name: 'Play 03 Short tone.wav' }).click()
    await expect.poll(() => isPlaying(other)).toBe(true)

    // Sharing ends while the page of the other user is open: its next request finds nothing.
    await page.goto('/settings/admin/libraries')
    await page.getByRole('button', { name: 'Stop sharing' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Stop sharing' }).click()
    await expect(page.getByText(/is no longer shared\.$/).first()).toBeAttached()
    await other.getByRole('button', { name: 'Play 01 Long tone.wav' }).click()
    await expect(player(other).getByRole('alert')).toContainText('its folder out of reach')
    await other.reload()
    await expect(other.getByRole('heading', { name: 'Entry not found' })).toBeVisible()
    await other.goto('/library?q=tunes')
    await expect(status(other)).not.toBeEmpty()
    await expect(results(other)).toHaveCount(0)
  } finally {
    await member.close()
    await page.goto('/library')
    const deleted = await page.evaluate(async (email) => {
      const { users } = await (await fetch('/api/v1/admin/users')).json()
      const { id } = users.find((user: { email: string }) => user.email === email)

      return (await fetch(`/api/v1/admin/users/${id}`, { method: 'DELETE' })).status
    }, 'nora@example.com')
    expect.soft(deleted).toBe(204)
  }
})

// The folder that holds a Calibre library, in the one that the service has open. It is there only for this test.
const calibre = join(root, 'calibre')

// A made-up database of Calibre with the tables that ToneSmith reads. "Warm Hands" has the tag Guitar and a file, "Cold
// Soups" another tag, and "Quiet Chords" the tag Guitar and no file.
const database = `
  CREATE TABLE books (id INTEGER PRIMARY KEY, title TEXT, sort TEXT, author_sort TEXT, uuid TEXT, timestamp TIMESTAMP,
    pubdate TIMESTAMP, last_modified TIMESTAMP, series_index REAL DEFAULT 1, path TEXT, has_cover BOOL DEFAULT 0);
  CREATE TABLE authors (id INTEGER PRIMARY KEY, name TEXT, sort TEXT);
  CREATE TABLE books_authors_link (id INTEGER PRIMARY KEY, book INTEGER, author INTEGER);
  CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT);
  CREATE TABLE books_tags_link (id INTEGER PRIMARY KEY, book INTEGER, tag INTEGER);
  CREATE TABLE series (id INTEGER PRIMARY KEY, name TEXT);
  CREATE TABLE books_series_link (id INTEGER PRIMARY KEY, book INTEGER, series INTEGER);
  CREATE TABLE publishers (id INTEGER PRIMARY KEY, name TEXT);
  CREATE TABLE books_publishers_link (id INTEGER PRIMARY KEY, book INTEGER, publisher INTEGER);
  CREATE TABLE ratings (id INTEGER PRIMARY KEY, rating INTEGER);
  CREATE TABLE books_ratings_link (id INTEGER PRIMARY KEY, book INTEGER, rating INTEGER);
  CREATE TABLE languages (id INTEGER PRIMARY KEY, lang_code TEXT);
  CREATE TABLE books_languages_link (id INTEGER PRIMARY KEY, book INTEGER, lang_code INTEGER, item_order INTEGER);
  CREATE TABLE comments (id INTEGER PRIMARY KEY, book INTEGER, text TEXT);
  CREATE TABLE identifiers (id INTEGER PRIMARY KEY, book INTEGER, type TEXT, val TEXT);
  CREATE TABLE data (id INTEGER PRIMARY KEY, book INTEGER, format TEXT, uncompressed_size INTEGER, name TEXT);
  CREATE TABLE custom_columns (id INTEGER PRIMARY KEY, label TEXT, name TEXT, datatype TEXT, is_multiple BOOL,
    normalized BOOL, mark_for_delete BOOL);
  INSERT INTO books (id, title, uuid, path, last_modified) VALUES
    (1, 'Warm Hands', 'made-up-1', 'Iris Sample/Warm Hands (1)', ''),
    (2, 'Cold Soups', 'made-up-2', 'Iris Sample/Cold Soups (2)', ''),
    (3, 'Quiet Chords', 'made-up-3', 'Iris Sample/Quiet Chords (3)', '');
  INSERT INTO authors (id, name) VALUES (1, 'Iris Sample');
  INSERT INTO books_authors_link (book, author) VALUES (1, 1), (2, 1), (3, 1);
  INSERT INTO tags (id, name) VALUES (1, 'Guitar'), (2, 'Kitchen');
  INSERT INTO books_tags_link (book, tag) VALUES (1, 1), (2, 2), (3, 1);
  INSERT INTO comments (book, text) VALUES (1, '<p>Warm-ups for <b>cold mornings</b></p>');
  INSERT INTO data (book, format, uncompressed_size, name) VALUES (1, 'PDF', 1, 'Warm Hands');
`

test('connects a Calibre library by a tag, changes it and disconnects', async ({ page }) => {
  onDisk(() => {
    mkdirSync(join(calibre, 'Iris Sample/Warm Hands (1)'), { recursive: true })
    writeFileSync(join(calibre, 'Iris Sample/Warm Hands (1)/Warm Hands.pdf'), '%PDF-1.4\n%%EOF\n')
    const db = new DatabaseSync(join(calibre, 'metadata.db'))
    db.exec(database)
    db.close()
  })

  const card = page.getByRole('listitem').filter({ hasText: calibre })
  // finds waits until the search for Iris has these books and no others.
  const finds = async (...titles: string[]) => {
    await expect(async () => {
      await page.goto('/library?q=iris')
      await expect(status(page)).not.toBeEmpty()
      await expect(results(page)).toHaveCount(titles.length, { timeout: 1000 })
      for (const title of titles) {
        await expect(results(page).filter({ hasText: title })).toHaveCount(1, { timeout: 1000 })
      }
    }).toPass()
  }
  try {
    await page.goto('/settings/admin/libraries')
    await page.getByRole('button', { name: 'Connect a folder' }).click()
    const dialog = page.getByRole('dialog', { name: 'Connect a folder' })
    await dialog.getByRole('button', { name: 'Open' }).click()
    const row = dialog.getByRole('listitem').filter({ hasText: 'Calibre library' })
    await expect(row).toHaveCount(1)
    await row.getByRole('button', { name: 'Choose' }).click()
    const tag = dialog.getByRole('combobox', { name: 'Tag of the books' })
    await dialog.getByRole('button', { name: 'Connect folder' }).click()
    await expect(tag).toBeFocused()
    await tag.selectOption('Guitar (2 books)')
    await dialog.getByRole('button', { name: 'Connect folder' }).click()
    await expect(dialog).toBeHidden()

    await finds('Quiet Chords', 'Warm Hands')
    await openBook(page, 'Warm Hands')
    await expect(page.locator('[data-description]')).toHaveText('Warm-ups for cold mornings')
    await expect(page.getByRole('link', { name: 'Open Warm Hands.pdf' })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Where it comes from' })).toHaveCount(0)
    await openBook(page, 'Quiet Chords')
    await expect(page.getByText('On paper')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Delete' })).toHaveCount(0)

    await page.goto('/settings/admin/libraries')
    await card.getByRole('button', { name: 'Change tag' }).click()
    const question = page.getByRole('alertdialog', { name: /^Change the tag/ })
    await question.getByRole('combobox').selectOption('Kitchen (1 book)')
    await question.getByRole('button', { name: 'Change tag' }).click()
    await expect(card.getByText('Kitchen')).toBeVisible()
    await finds('Cold Soups')
  } finally {
    await page.goto('/settings/admin/libraries')
    await expect(page.getByRole('button', { name: 'Connect a folder' })).toBeVisible()
    if ((await card.count()) > 0) {
      await card.getByRole('button', { name: 'Disconnect' }).click()
      await page.getByRole('alertdialog').getByRole('button', { name: 'Disconnect' }).click()
      await expect(card).toHaveCount(0)
    }
    onDisk(() => rmSync(calibre, { recursive: true, force: true }))
  }
  await finds()
})

// epub makes an e-book with that cover.
const epub = (title: string, author: string, cover: Buffer) =>
  archive({
    mimetype: 'application/epub+zip',
    'META-INF/container.xml':
      '<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles>' +
      '<rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>',
    'book.opf':
      '<package xmlns="http://www.idpf.org/2007/opf" version="3.0">' +
      '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">' +
      `<dc:title>${title}</dc:title><dc:creator>${author}</dc:creator></metadata><manifest>` +
      '<item id="cover" href="cover.jpg" media-type="image/jpeg" properties="cover-image"/>' +
      '</manifest></package>',
    'cover.jpg': cover,
  })

// drawnCover has the browser draw the cover of a book.
async function drawnCover(page: Page) {
  const image = await page.evaluate(() => {
    const canvas = Object.assign(document.createElement('canvas'), { width: 400, height: 600 })
    const context = canvas.getContext('2d')!
    context.fillStyle = 'teal'
    context.fillRect(0, 0, 400, 600)
    context.fillStyle = 'white'
    for (let string = 0; string < 6; string++) {
      context.fillRect(90 + 44 * string, 120, 2 + string, 360)
    }

    return canvas.toDataURL('image/jpeg').split(',')[1]!
  })

  return Buffer.from(image, 'base64')
}

// 003/US2, scenario 2.
test('an e-book and its discs in another library are one book, until they are separated', async ({
  page,
}) => {
  const discs = join(root, 'discs')
  const ebooks = join(root, 'ebooks')
  onDisk(() => {
    mkdirSync(join(discs, 'Books/Olga Example - Slow Mornings/CD'), { recursive: true })
    writeFileSync(join(discs, 'Books/Olga Example - Slow Mornings/CD/01 Dew.mp3'), 'made up')
    mkdirSync(join(ebooks, 'Books'), { recursive: true })
  })

  const heading = page.getByRole('heading', { name: 'Slow mornings', exact: true })
  const cover = page.locator('[data-cover] img')
  const isShown = () =>
    cover.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0)
  // finds waits until so many entries have this title, in any case.
  const finds = async (count: number) => {
    await expect(async () => {
      await page.goto('/library?q=slow+mornings')
      await expect(status(page)).not.toBeEmpty()
      await expect(results(page)).toHaveCount(count, { timeout: 1000 })
    }).toPass()
  }
  try {
    await page.goto('/library')
    const drawn = await drawnCover(page)
    onDisk(() =>
      writeFileSync(
        join(ebooks, 'Books/mornings.epub'),
        epub('Slow mornings', 'Olga Example', drawn),
      ),
    )
    await connectFolder(page, 'discs')
    await finds(1)
    await connectFolder(page, 'ebooks')

    // Two entries meanwhile, and then one with both, by the names in the e-book.
    await expect(async () => {
      await finds(1)
      await openBook(page, 'Slow mornings')
      await expect(page.getByText('01 Dew.mp3')).toBeAttached({ timeout: 1000 })
    }).toPass()
    await expect(page.getByRole('link', { name: 'Download mornings.epub' })).toBeVisible()
    await expect(page.getByText('Joined by itself, as title and author are equal')).toBeVisible()

    // Nothing moves when the cover comes.
    let release = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    await page.route('**/cover', async (route) => {
      await held
      await route.continue()
    })
    await page.reload()
    await expect(heading).toBeVisible()
    await expect(cover).toBeHidden()
    const places = () =>
      controls(page)
        .or(page.getByRole('heading'))
        .evaluateAll((all) => all.map((one) => JSON.stringify(one.getBoundingClientRect())))
    const before = await places()
    release()
    await expect(cover).toBeVisible()
    expect(await isShown()).toBe(true)
    expect(await places()).toEqual(before)
    await page.unroute('**/cover')

    for (const width of [360, 1280]) {
      await page.setViewportSize({ width, height: 800 })
      await expectToFit(page, width, seen(page))
      await expectNoViolations(page)
    }

    await page.getByRole('button', { name: 'Separate' }).first().press('Enter')
    await expect(page.getByRole('button', { name: 'Separate' })).toHaveCount(0)
    await expect(page.getByText('01 Dew.mp3')).toHaveCount(0)
    await finds(2)
  } finally {
    for (const path of [discs, ebooks]) {
      await page.goto('/settings/admin/libraries')
      await expect(page.getByRole('button', { name: 'Connect a folder' })).toBeVisible()
      const card = page.getByRole('listitem').filter({ hasText: path })
      if ((await card.count()) > 0) {
        await card.getByRole('button', { name: 'Disconnect' }).click()
        await page.getByRole('alertdialog').getByRole('button', { name: 'Disconnect' }).click()
        await expect(card).toHaveCount(0)
      }
      onDisk(() => rmSync(path, { recursive: true, force: true }))
    }
  }
})
