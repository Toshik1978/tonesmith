import { chromium, expect, test, type Locator, type Page } from '@playwright/test'

import { expectNoViolations, expectToFit, themes, useTheme } from './helpers'

// ConfirmDialog and ToastHost in a real browser, on the harness page (src/pages/dev/DialogHarness.vue) that the Vite
// development server serves next to the service (see playwright.config.ts). jsdom does not model the top layer, the
// inertness of the page behind a modal dialog or focus, so these are the tests that show the parts work.

const harnessPort = process.env.TONESMITH_E2E_HARNESS_PORT ?? '5199'
const harness = `http://127.0.0.1:${harnessPort}/__harness/dialog`

async function openDialog(page: Page) {
  await page.goto(harness)
  const opener = page.getByRole('button', { name: 'Open dialog' })
  await opener.focus()
  await opener.click()
  const dialog = page.getByRole('alertdialog', { name: 'Delete note' })
  await expect(dialog).toBeVisible()

  return { opener, dialog }
}

// insideDialog says whether the focused element is in the dialog.
function insideDialog(dialog: Locator) {
  return dialog.evaluate((element) => element.contains(document.activeElement))
}

// topAt says whether the element is what a user would hit at its own centre: nothing is drawn over it and the
// page behind a modal dialog is not in the way.
function topAt(target: Locator) {
  return target.evaluate((element) => {
    const box = element.getBoundingClientRect()
    const hit = document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)

    return hit !== null && element.contains(hit)
  })
}

test.describe('confirm dialog', () => {
  test('closes on Escape and returns the focus to the button that opened it', async ({ page }) => {
    const { opener, dialog } = await openDialog(page)

    await page.keyboard.press('Escape')

    await expect(dialog).toBeHidden()
    await expect(opener).toBeFocused()
  })

  test('closes on its cancel button and on a click on the backdrop, returning the focus each time', async ({
    page,
  }) => {
    const { opener, dialog } = await openDialog(page)

    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toBeHidden()
    await expect(opener).toBeFocused()

    await opener.click()
    await expect(dialog).toBeVisible()
    await page.mouse.click(4, 4)
    await expect(dialog).toBeHidden()
    await expect(opener).toBeFocused()
  })

  test('does not close when a click lands inside it', async ({ page }) => {
    const { dialog } = await openDialog(page)

    await dialog.getByText('The note is lost.').click()

    await expect(dialog).toBeVisible()
  })

  test('keeps Tab and Shift+Tab inside it, however often they are pressed', async ({ page }) => {
    const { dialog } = await openDialog(page)
    expect(await insideDialog(dialog)).toBe(true)

    for (let press = 0; press < 8; press++) {
      await page.keyboard.press('Tab')
      expect(await insideDialog(dialog), `Tab ${press + 1}`).toBe(true)
    }
    for (let press = 0; press < 8; press++) {
      await page.keyboard.press('Shift+Tab')
      expect(await insideDialog(dialog), `Shift+Tab ${press + 1}`).toBe(true)
    }
  })

  test('fits a phone screen and has no accessibility violations in either theme', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 360, height: 640 })
    const { dialog } = await openDialog(page)

    const box = (await dialog.locator('[data-dialog-box]').boundingBox())!
    expect(box.x).toBeGreaterThanOrEqual(0)
    expect(box.x + box.width).toBeLessThanOrEqual(360)
    await expectNoViolations(page, { within: '[role="alertdialog"]' })
  })

  test('scrolls a long text inside its box, which stays in the middle of a low screen', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 360, height: 400 })
    const { dialog } = await openDialog(page)
    await dialog.getByText('The note is lost.').evaluate((text) => {
      text.textContent = 'The note is lost. '.repeat(200)
    })

    const box = dialog.locator('[data-dialog-box]')
    const { x, y, width, height } = (await box.boundingBox())!
    expect(x).toBeGreaterThan(0)
    expect(y).toBeGreaterThan(0)
    expect(x + width).toBeLessThan(360)
    expect(y + height).toBeLessThan(400)
    expect(Math.abs(y - (400 - y - height))).toBeLessThanOrEqual(1)
    const confirm = dialog.getByRole('button', { name: 'Delete' })
    await expect(confirm).not.toBeInViewport()
    await confirm.scrollIntoViewIfNeeded()
    await expect(confirm).toBeInViewport()
    expect(await box.evaluate((element) => element.scrollTop)).toBeGreaterThan(0)
  })

  // A headless browser hides its scrollbars unless it is told not to, and without one nothing could jump.
  test('holds the page behind it still: it neither scrolls nor moves sideways', async () => {
    const browser = await chromium.launch({ ignoreDefaultArgs: ['--hide-scrollbars'] })
    try {
      const page = await browser.newPage()
      await page.goto(harness)
      await page.evaluate(() => {
        const filler = document.createElement('div')
        filler.style.height = '300vh'
        document.body.append(filler)
      })
      const opener = page.getByRole('button', { name: 'Open dialog' })
      // At the right end of the top bar, so it moves when the page gets wider.
      const menu = page.locator('header button')
      const before = (await menu.boundingBox())!
      const scrolled = () => page.evaluate(() => window.scrollY)

      await opener.click()
      await expect(page.getByRole('alertdialog')).toBeVisible()
      expect((await menu.boundingBox())!.x).toBe(before.x)
      // The place of the scrollbar, at the right edge, is dimmed as the page beside it is.
      const pixel = (x: number) => page.screenshot({ clip: { x, y: 600, width: 1, height: 1 } })
      expect(await pixel(1279)).toEqual(await pixel(1200))
      // Over the backdrop, then a turn of the wheel, which the browser applies a moment later.
      await page.mouse.move(4, 4)
      await page.mouse.wheel(0, 500)
      await page.waitForTimeout(300)
      expect(await scrolled()).toBe(0)

      await page.keyboard.press('Escape')
      await page.mouse.wheel(0, 500)
      await expect.poll(scrolled).toBeGreaterThan(0)
    } finally {
      await browser.close()
    }
  })
})

test.describe('toasts', () => {
  test('show over the page when no dialog is open', async ({ page }) => {
    await page.goto(harness)

    await page.getByRole('button', { name: 'Show page toast' }).click()

    const toast = page.locator('[data-toast]').getByText('Page toast')
    await expect(toast).toBeVisible()
    expect(await topAt(toast)).toBe(true)
  })

  test('have both live regions in the page before the first toast, and say the message without the button', async ({
    page,
  }) => {
    await page.goto(harness)
    await expect(page.locator('[aria-live="polite"]')).toBeAttached()
    await expect(page.locator('[aria-live="assertive"]')).toBeAttached()

    await page.getByRole('button', { name: 'Show page toast' }).click()

    const region = page.locator('[aria-live="polite"]')
    await expect(region).toHaveText('Info: Page toast')
    await expect(region.getByRole('button')).toHaveCount(0)
  })

  test('appear without an animation, also while another toast is shown', async ({ page }) => {
    await page.goto(harness)
    const show = page.getByRole('button', { name: 'Show page toast' })

    await show.click()
    await show.click()

    // The computed name is read, not the running animations, because one ends after a moment and the check would then
    // pass on a slow machine.
    const toasts = page.locator('[data-toast]')
    await expect(toasts).toHaveCount(2)
    expect(
      await toasts.evaluateAll((all) => all.map((toast) => getComputedStyle(toast).animationName)),
    ).toEqual(['none', 'none'])
  })

  test('stay while the pointer is on them', async ({ page }) => {
    await page.clock.install()
    await page.goto(harness)
    await page.getByRole('button', { name: 'Show page toast' }).click()
    const toast = page.locator('[data-toast]')

    await toast.hover()
    await page.clock.runFor(20_000)
    await expect(toast).toBeVisible()

    await page.mouse.move(0, 0)
    await page.clock.runFor(6_000)
    await expect(toast).toHaveCount(0)
  })

  test('stay while the keyboard focus is on them, and go when the dismiss button is pressed', async ({
    page,
  }) => {
    await page.clock.install()
    await page.goto(harness)
    await page.getByRole('button', { name: 'Show page toast' }).click()
    const toast = page.locator('[data-toast]')
    const dismiss = toast.getByRole('button', { name: 'Dismiss notification' })

    await dismiss.focus()
    await page.clock.runFor(20_000)
    await expect(toast).toBeVisible()

    await page.keyboard.press('Enter')
    await expect(toast).toHaveCount(0)
    await page.clock.runFor(60_000)
    await expect(toast).toHaveCount(0)
  })

  test('show above an open dialog, are announced from a live region and can be dismissed', async ({
    page,
  }) => {
    const { dialog } = await openDialog(page)
    // Both regions moved into the dialog with the toasts, before the first toast is shown there.
    await expect(dialog.locator('[aria-live="polite"]')).toBeAttached()
    await expect(dialog.locator('[aria-live="assertive"]')).toBeAttached()

    await dialog.getByRole('button', { name: 'Save' }).click()
    const toast = page.locator('[data-toast]').getByText('Saved')
    await expect(toast).toBeVisible()
    // The toast is drawn over the dialog and is part of it, so the inert page does not hide it from assistive technology.
    expect(await topAt(toast)).toBe(true)
    await expect(dialog.locator('[aria-live="polite"]')).toContainText('Saved')
    await expect(dialog.locator('[aria-live="polite"]')).toHaveAttribute('aria-live', 'polite')

    await dialog.getByRole('button', { name: 'Fail' }).click()
    const alert = dialog.locator('[aria-live="assertive"]')
    await expect(alert).toContainText('Could not save')
    await expect(alert).toHaveAttribute('aria-live', 'assertive')

    await page.getByRole('button', { name: 'Dismiss notification' }).first().click()
    await expect(toast).toBeHidden()
    await dialog.getByRole('button', { name: 'Dismiss notification' }).click()
    await expect(alert).not.toContainText('Could not save')
    await expect(dialog.locator('[data-toast]')).toHaveCount(0)
    await expect(dialog).toBeVisible()
  })

  test('can be reached with the keyboard while a dialog is open, without leaving it', async ({
    page,
  }) => {
    const { dialog } = await openDialog(page)
    await dialog.getByRole('button', { name: 'Fail' }).click()
    const dismiss = dialog
      .locator('[data-toast]')
      .getByRole('button', { name: 'Dismiss notification' })

    await dismiss.focus()
    await expect(dismiss).toBeFocused()
    await page.keyboard.press('Enter')

    await expect(dialog.locator('[aria-live="assertive"]')).not.toContainText('Could not save')
    expect(await insideDialog(dialog)).toBe(true)
  })

  test('go back to the page when the dialog closes', async ({ page }) => {
    const { dialog } = await openDialog(page)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.locator('[aria-live="polite"]')).toContainText('Saved')

    await page.keyboard.press('Escape')

    await expect(dialog).toBeHidden()
    const toast = page.locator('[data-toast]').getByText('Saved')
    await expect(toast).toBeVisible()
    expect(await topAt(toast)).toBe(true)
  })

  test('keep their contrast in either theme when the dismiss button is hovered', async ({
    page,
  }) => {
    await page.goto(harness)
    await page.getByRole('button', { name: 'Show page toast' }).click()
    const dismiss = page
      .locator('[data-toast]')
      .getByRole('button', { name: 'Dismiss notification' })

    await dismiss.hover()

    await expectNoViolations(page, { within: '[data-toast]' })
  })

  test('fit a phone screen with a long text, with the dismiss button beside it', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 360, height: 640 })
    await page.goto(harness)
    await page.getByRole('button', { name: 'Show page toast' }).click()
    const toast = page.locator('[data-toast]')
    // The pointer holds the toast, so that it does not time out while it is measured.
    await toast.hover()
    await toast.locator('p').evaluate((text) => {
      text.append(' The note could not be saved.'.repeat(6), ' ', 'x'.repeat(80))
    })

    const box = (await toast.boundingBox())!
    const text = (await toast.locator('p').boundingBox())!
    const button = (await toast.getByRole('button').boundingBox())!
    expect(box.x).toBeGreaterThanOrEqual(16)
    expect(box.x + box.width).toBeLessThanOrEqual(360 - 16)
    expect(button.x).toBeGreaterThanOrEqual(text.x + text.width)
    expect(button.x + button.width).toBeLessThanOrEqual(box.x + box.width)
    expect(button.width).toBeGreaterThanOrEqual(44)
    expect(button.height).toBeGreaterThanOrEqual(44)
  })
})

// The navigation of the sections, on the harness page and on their own. The API is answered here with a made-up user, for
// whom as much waits to be sorted as the number has room for: nobody signs in.
const sections = ['Library', 'To sort, 1,234 waiting']
const waiting = { items: [], next_cursor: null, total: 1234, libraries: 1 }
const longName = 'Maximiliane Alexandra Featherstonehaugh-Worthington'

async function openSignedIn(page: Page, path: string, displayName = 'Ada Example') {
  await page.route('**/api/v1/me', (route) =>
    route.fulfill({
      json: {
        id: '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10',
        email: 'ada@example.com',
        display_name: displayName,
        is_admin: false,
        has_password: true,
        has_authenticator: false,
        has_passkey: false,
        can_sign_in_again: true,
        external_auth: false,
        created_at: '2026-01-02T03:04:05Z',
      },
    }),
  )
  await page.route('**/api/v1/library/entries*', (route) =>
    route.fulfill({ json: { results: [], next_cursor: null, has_libraries: false } }),
  )
  await page.route('**/api/v1/library/unsorted*', (route) => route.fulfill({ json: waiting }))
  await page.route('**/api/v1/library/placements*', (route) =>
    route.fulfill({ json: { placements: [], next_cursor: null } }),
  )
  await page.route('**/api/v1/version', (route) =>
    route.fulfill({ json: { version: '1.2.3', commit: 'abc', built_at: '' } }),
  )
  await page.goto(new URL(path, harness).href)
}

const nav = (page: Page) => page.getByRole('navigation', { name: 'Main' })
const account = (page: Page) => page.getByRole('button', { name: /^Account: / })

async function boxOf(target: Locator) {
  const box = (await target.boundingBox())!

  return { ...box, right: box.x + box.width, bottom: box.y + box.height }
}

// expectInWindow fails when the element sticks out of the window at a side.
async function expectInWindow(page: Page, target: Locator) {
  const box = await boxOf(target)
  expect(box.x).toBeGreaterThanOrEqual(0)
  expect(box.right).toBeLessThanOrEqual(await page.evaluate(() => document.body.clientWidth))
}

// expectSectionsWhole fails unless the links stand beside each other in the window, each large enough for a finger
// and with its whole name inside it.
async function expectSectionsWhole(page: Page) {
  await expect(nav(page).getByRole('link')).toHaveCount(sections.length)
  let right = 0
  for (const section of sections) {
    const link = nav(page).getByRole('link', { name: section, exact: true })
    await expect(link).toBeVisible()
    await expectInWindow(page, link)
    const box = await boxOf(link)
    expect(box.width).toBeGreaterThanOrEqual(44)
    expect(box.height).toBeGreaterThanOrEqual(44)
    expect(box.x).toBeGreaterThanOrEqual(right)
    right = box.right
    const name = await link.evaluate((element) => {
      const range = document.createRange()
      range.selectNodeContents(element.querySelector('[data-label]')!)
      const { left, right } = range.getBoundingClientRect()

      return { left, right }
    })
    expect(name.left).toBeGreaterThanOrEqual(box.x)
    expect(name.right).toBeLessThanOrEqual(box.right)
  }
}

async function expectCurrent(page: Page, section: string) {
  const current = nav(page).locator('[aria-current="page"]')
  await expect(current).toHaveCount(1)
  await expect(current).toContainText(section)
}

// expectNothingCovered fails when a toast, the field at the end of the harness page as it takes the focus, or the end of
// the page is not within clear, the height that a bar at the bottom leaves of the window. It leaves the page scrolled to
// its end.
async function expectNothingCovered(page: Page, clear: number) {
  const show = page.getByRole('button', { name: 'Show page toast' })
  await show.click()
  expect((await boxOf(page.locator('[data-toast]'))).bottom).toBeLessThanOrEqual(clear)
  await page.getByRole('button', { name: 'Dismiss notification' }).click()

  // The field takes the focus from the keyboard while it lies at the lower edge of the window, where a bar covers it.
  // Its outline is 4 px wide.
  const field = page.getByRole('textbox', { name: 'Last field' })
  await field.evaluate((element) => {
    window.scrollBy(0, element.getBoundingClientRect().bottom - window.innerHeight)
  })
  await show.evaluate((element) => (element as HTMLElement).focus({ preventScroll: true }))
  await page.keyboard.press('Tab')
  await expect(field).toBeFocused()
  await expect.poll(async () => (await boxOf(field)).bottom + 4).toBeLessThanOrEqual(clear)

  // At the end of the page the field is the last content.
  await field.blur()
  await page.keyboard.press('End')
  await expect
    .poll(() =>
      page.evaluate(() => {
        const { scrollTop, scrollHeight, clientHeight } = document.documentElement

        return scrollHeight - clientHeight - scrollTop
      }),
    )
    .toBeLessThan(1)
  expect((await boxOf(field)).bottom).toBeLessThanOrEqual(clear)
}

test.describe('navigation', () => {
  // bar is the height of the bar at the bottom; 0 where the sections stand in the top bar.
  const windows = [
    { width: 360, height: 800, bar: 64 },
    { width: 640, height: 360, bar: 48 },
    // An unfolded phone, held upright.
    { width: 755, height: 637, bar: 0 },
    { width: 800, height: 360, bar: 0 },
    { width: 1280, height: 800, bar: 0 },
  ]

  for (const { width, height, bar } of windows) {
    test(`at ${width} by ${height} covers nothing of the page`, async ({ page }) => {
      await page.setViewportSize({ width, height })
      await openSignedIn(page, '/__harness/dialog')
      // What a bar at the bottom leaves of the window.
      const clear = height - bar

      await expectSectionsWhole(page)
      await expect(nav(page).locator('[aria-current]')).toHaveCount(0)
      const place = await boxOf(nav(page))
      if (bar) {
        expect(place.height).toBe(bar)
        expect(place.bottom).toBe(height)
      } else {
        expect(place.bottom).toBeLessThanOrEqual((await boxOf(page.locator('header'))).bottom)
      }
      // The label of the field is a line of text, which nobody has to press.
      await expectToFit(page, width, page.locator('a:visible, button:visible, input:visible'))

      await expectNothingCovered(page, clear)
      // The bar has stayed where it was while the page scrolled.
      if (bar) {
        expect(await boxOf(nav(page))).toEqual(place)
      }
      await expectNoViolations(page)
    })
  }

  for (const { width, height } of windows) {
    test(`the number at To sort moves nothing at ${width} by ${height}`, async ({ page }) => {
      await page.setViewportSize({ width, height })
      await openSignedIn(page, '/library')
      await expect(nav(page).getByRole('link', { name: sections[1] })).toBeVisible()
      let answer = () => {}
      const answered = new Promise<void>((resolve) => (answer = resolve))
      await page.route('**/api/v1/library/unsorted*', async (route) => {
        await answered
        await route.fulfill({ json: waiting })
      })
      await page.reload()
      const names = nav(page).locator('a > [data-label], a > svg')
      const boxes = async () => Promise.all((await names.all()).map((name) => boxOf(name)))
      await expect(nav(page).getByRole('link', { name: 'To sort', exact: true })).toBeVisible()
      const before = await boxes()

      answer()
      const number = nav(page).locator('[data-count]')
      await expect(number).toBeVisible()

      expect(await boxes()).toEqual(before)
      // Beside the name and in the window, on the ground of the current section as well.
      const [name, icon] = [before.at(-1)!, before.at(-2)!]
      for (const current of ['Library', 'To sort']) {
        await nav(page).getByRole('link', { name: current }).click()
        await expectCurrent(page, current)
        await expectInWindow(page, number)
        const box = await boxOf(number)
        for (const other of [name, icon]) {
          const isApart =
            box.x >= other.right ||
            box.right <= other.x ||
            box.y >= other.bottom ||
            box.bottom <= other.y
          expect(isApart, `${JSON.stringify(box)} ${JSON.stringify(other)}`).toBe(true)
        }
        await expectNoViolations(page, { within: 'header' })
      }
    })
  }

  // The two ways in which text is made twice as large: by the page, and by the browser's own setting.
  const enlargements = [
    {
      by: 'a root font of 32 px',
      enlarge: (page: Page) =>
        page.evaluate(() => {
          document.documentElement.style.fontSize = '32px'
        }),
    },
    {
      by: 'a browser font of 32 px',
      enlarge: async (page: Page) => {
        const devtools = await page.context().newCDPSession(page)
        await devtools.send('Page.enable')
        await devtools.send('Page.setFontSizes', { fontSizes: { standard: 32 } })
      },
    },
  ]

  for (const { by, enlarge } of enlargements) {
    test(`keeps everything in reach and uncovered at 360 px with ${by}`, async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 800 })
      await openSignedIn(page, '/__harness/dialog', longName)
      await expect(account(page)).toBeVisible()
      await enlarge(page)
      await expect(page.locator('html')).toHaveCSS('font-size', '32px')

      await expectSectionsWhole(page)
      await expectToFit(page, 360)
      await expectInWindow(page, account(page))
      // Enough of the name to read, not only its ellipsis.
      expect((await boxOf(account(page).locator('span'))).width).toBeGreaterThanOrEqual(150)
      await account(page).click()
      await expectInWindow(page, page.locator('[data-menu]'))
      await page.keyboard.press('Escape')

      // The bar is twice as high, as its height is in rem.
      const place = await boxOf(nav(page))
      expect(place.height).toBe(128)
      await expectNothingCovered(page, place.y)
      expect(await boxOf(nav(page))).toEqual(place)
      await expectNoViolations(page)

      for (const section of ['To sort', 'Library']) {
        await nav(page).getByRole('link', { name: section }).click()
        await expectCurrent(page, section)
      }
    })
  }

  for (const width of [360, 720]) {
    test(`keeps the top bar in one row at ${width} px with a long name`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 })
      await openSignedIn(page, '/__harness/dialog', longName)

      const name = account(page).locator('span')
      await expect(name).toBeVisible()
      // One row of controls of 44 px, with 8 px above and below and the line under it.
      expect((await boxOf(page.locator('header'))).height).toBe(61)
      expect(await name.evaluate((text) => text.scrollWidth > text.clientWidth)).toBe(true)
      await expectInWindow(page, account(page))
      await account(page).click()
      await expectInWindow(page, page.locator('[data-menu]'))
    })
  }
})

// The sample song page (src/pages/dev/SampleSongPage.vue) tries the visual rules that later features will follow.
const kinds = ['tab', 'lesson', 'rig', 'track', 'book', 'note']

// colourOf is the computed value of a token of style.css in the theme of the page.
function colourOf(page: Page, token: string) {
  return page.evaluate((name) => {
    const probe = document.body.appendChild(document.createElement('div'))
    probe.style.color = `var(${name})`
    const { color } = getComputedStyle(probe)
    probe.remove()

    return color
  }, token)
}

test.describe('sample song page', () => {
  for (const width of [360, 1280]) {
    test(`fits ${width} px, breaks long names and has no accessibility violations`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 800 })
      await openSignedIn(page, '/__harness/song')
      await expect(account(page)).toBeVisible()

      await expectToFit(page, width)
      const names = page.locator('main [data-name]')
      expect(await names.count()).toBeGreaterThan(0)
      for (const name of await names.all()) {
        const { overflow, right, limit } = await name.evaluate((element) => ({
          overflow: element.scrollWidth - element.clientWidth,
          right: element.getBoundingClientRect().right,
          limit: element.parentElement!.getBoundingClientRect().right,
        }))
        expect(overflow).toBeLessThanOrEqual(0)
        expect(right).toBeLessThanOrEqual(limit)
      }
      const columns = new Set<number>()
      for (const block of await page.locator('main [data-kind]').all()) {
        columns.add((await boxOf(block)).x)
      }
      expect(columns.size > 1).toBe(width > 360)
      await expectNoViolations(page)
    })
  }

  test('shows a focus outline on every control that Tab reaches', async ({ page }) => {
    await openSignedIn(page, '/__harness/song')
    const buttons = page.locator('main').getByRole('button')
    await expect(buttons.first()).toBeVisible()

    // A press on the title sets where Tab goes on from.
    await page.locator('main h2').click()
    for (const button of await buttons.all()) {
      await page.keyboard.press('Tab')
      await expect(button).toBeFocused()
      await expect(button).toHaveCSS('outline-style', 'solid')
      await expect(button).toHaveCSS('outline-width', '2px')
    }
  })

  test('fills the block of each kind with its colour, under its name', async ({ page }) => {
    await openSignedIn(page, '/__harness/song')
    await expect(page.locator('main [data-kind]')).toHaveCount(kinds.length)

    for (const theme of themes) {
      await useTheme(page, theme)
      for (const kind of kinds) {
        const block = page.locator(`main [data-kind="${kind}"]`)
        const name = kind[0]!.toUpperCase() + kind.slice(1)
        await expect(block.getByText(name, { exact: true })).toBeVisible()
        await expect(block).toHaveCSS(
          'background-color',
          await colourOf(page, `--color-kind-${kind}`),
        )
      }
    }
  })

  test('outlines what is missing with dashes and offers one action', async ({ page }) => {
    await openSignedIn(page, '/__harness/song')
    const missing = page.locator('main [data-missing]')
    await expect(missing).toHaveCSS('border-top-style', 'dashed')

    for (const theme of themes) {
      await useTheme(page, theme)
      await expect(missing).toHaveCSS(
        'border-top-color',
        await colourOf(page, '--color-kind-lesson-line'),
      )
    }
    await expect(missing.getByText('Lesson', { exact: true })).toBeVisible()
    await expect(missing.locator('a, button, input, select, textarea')).toHaveCount(1)
  })

  test('writes the name and the value of each dial below it', async ({ page }) => {
    await openSignedIn(page, '/__harness/song')
    const dials = page.locator('main [data-dial]')
    await expect(dials.first()).toBeVisible()

    for (const dial of await dials.all()) {
      const drawing = await boxOf(dial.locator('svg[aria-hidden="true"]'))
      // The name has an element of its own, as the term also holds the drawing.
      for (const text of [dial.locator('dt span'), dial.locator('dd')]) {
        await expect(text).toHaveText(/\S/)
        expect((await boxOf(text)).y).toBeGreaterThanOrEqual(drawing.bottom)
      }
    }
  })
})
