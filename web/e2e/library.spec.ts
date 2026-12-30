import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'

import { expect, test, type Page } from '@playwright/test'

import { expectNoViolations, expectToFit } from './helpers'
import { environment } from './signUp'

// The Library against the service: an administrator without one connects a folder of made-up files, and finds them. The
// tests build on each other. What they connect and add is removed again, so that other specs find an empty Library.
test.describe.configure({ mode: 'serial' })
test.use({ storageState: environment('TONESMITH_E2E_SESSION') })

// The one folder that the service has open (scripts/e2e.sh).
const root = environment('TONESMITH_LIBRARY_ROOTS')
const folder = join(root, 'ada')
const book = 'Books/Jane Example - Guitar Care at Home'

const paperBook = 'Kitchen Table Chords'

// A book with hundreds of tracks in its folders.
const evenings = 'Books/Nora Testwell - Twelve Evenings'
const longFolder = 'Disc_3_with_everything_that_did_not_fit_on_the_first_two_discs'
const trackName = (index: number) => `${String(index + 1).padStart(3, '0')} Etude.mp3`

const files = [
  `${book}/Guitar Care at Home.pdf`,
  `${book}/humidity_chart_for_every_month_of_the_year_with_all_the_measurements.png`,
  'Courses/Tom Placeholder - Chords in Care/01 First steps.mp4',
  'Songs/The Placeholders/Careful Road.gp',
  'Songs/The Placeholders/Long Road/take.mp4',
  // More than the Library lists at once.
  ...Array.from(
    { length: 60 },
    (_, index) => `Tracks/Drill ${String(index + 1).padStart(2, '0')}.mp3`,
  ),
  `${evenings}/Twelve Evenings.pdf`,
  `${evenings}/List_of_all_the_etudes_with_their_tempo_and_the_page_that_they_are_on.txt`,
  ...['Disc 1', 'Disc 2'].flatMap((disc) =>
    Array.from({ length: 120 }, (_, index) => `${evenings}/${disc}/${trackName(index)}`),
  ),
  `${evenings}/Disc 1/Extras/Slow.mp3`,
  `${evenings}/${longFolder}/Fast.mp3`,
]

test.beforeAll(() => {
  for (const file of files) {
    mkdirSync(dirname(join(folder, file)), { recursive: true })
    writeFileSync(join(folder, file), 'made up')
  }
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
  rmSync(folder, { recursive: true, force: true })
})

const field = (page: Page) => page.getByRole('searchbox', { name: 'Search' })
const kind = (page: Page) => page.getByRole('combobox', { name: 'Kind' })
const results = (page: Page) => page.getByRole('list', { name: 'Library' }).getByRole('listitem')
const status = (page: Page) => page.locator('[data-found]')
const controls = (page: Page) =>
  page.locator('a:visible, button:visible, input:visible, select:visible')

test('an administrator without a library is led to connect a folder', async ({ page }) => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/library$/)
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
async function openEvenings(page: Page) {
  await page.goto('/library?q=evenings')
  await page.getByRole('link', { name: 'Twelve Evenings' }).press('Enter')
  await expect(page).toHaveURL(/\/library\/entries\/[0-9a-f-]{36}$/)
  await expect(page.getByRole('heading', { name: 'Twelve Evenings', level: 2 })).toBeVisible()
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

for (const width of [360, 1280]) {
  test(`the page of a book fits ${width} px and is accessible in both themes`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await openEvenings(page)
    await folders(page).nth(2).locator('summary').click()
    await expect(openFolder(page)).toHaveCount(1)

    await expectToFit(
      page,
      width,
      page.locator('a:visible, button:visible, summary:visible, label:visible'),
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
})
