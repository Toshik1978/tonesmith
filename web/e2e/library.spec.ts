import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'

import { expect, test, type Page } from '@playwright/test'

import { expectNoViolations, expectToFit } from './helpers'
import { environment } from './signUp'

// The Library against the service: an administrator without one connects a folder of made-up files, and finds them. The
// tests build on each other. What they connect is disconnected again, so that other specs find an empty Library.
test.describe.configure({ mode: 'serial' })
test.use({ storageState: environment('TONESMITH_E2E_SESSION') })

// The one folder that the service has open (scripts/e2e.sh).
const root = environment('TONESMITH_LIBRARY_ROOTS')
const folder = join(root, 'ada')
const book = 'Books/Jane Example - Guitar Care at Home'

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
})
