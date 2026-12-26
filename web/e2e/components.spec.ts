import { expect, test, type Locator, type Page } from '@playwright/test'

import { expectNoViolations } from './helpers'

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

    const box = (await dialog.locator('.modal-box').boundingBox())!
    expect(box.x).toBeGreaterThanOrEqual(0)
    expect(box.x + box.width).toBeLessThanOrEqual(360)
    await expectNoViolations(page, { within: '[role="alertdialog"]' })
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

    // DaisyUI animates what is added to its toast container. The computed name is read, not the running animations,
    // because those end after a quarter of a second and the check would then pass on a slow machine.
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

  test('keep their colours when the dismiss button is hovered, so their text keeps its contrast', async ({
    page,
  }) => {
    await page.goto(harness)
    await page.getByRole('button', { name: 'Show page toast' }).click()
    const toast = page.locator('[data-toast]')
    const dismiss = toast.getByRole('button', { name: 'Dismiss notification' })

    await dismiss.hover()

    const colours = await toast.evaluate((element) => {
      const button = element.querySelector('button')!
      const style = getComputedStyle(button)

      return {
        buttonText: style.color,
        buttonBackground: style.backgroundColor,
        toastText: getComputedStyle(element).color,
      }
    })
    expect(colours.buttonText).toBe(colours.toastText)
    expect(colours.buttonBackground).toBe('rgba(0, 0, 0, 0)')
  })
})
