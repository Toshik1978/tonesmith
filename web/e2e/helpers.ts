import { createHash } from 'node:crypto'
import { lstatSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { crc32, inflateRawSync } from 'node:zlib'

import AxeBuilder from '@axe-core/playwright'
import { expect, type Locator, type Page } from '@playwright/test'

// What the specs share to look at a page: both themes, the width of the screen and the accessibility check. A spec takes
// them from here and has no copy of its own, so that every page is held to the same rules. And what the
// specs do alike: archives, and the folders of the libraries.

export const themes = ['light', 'dark'] as const
export type Theme = (typeof themes)[number]

// useTheme forces a theme on the open page the way the application does (the data-theme attribute of the root).
export async function useTheme(page: Page, theme: Theme) {
  await page.evaluate(async (name) => {
    document.documentElement.setAttribute('data-theme', `tonesmith-${name}`)
    // The browser looks for what is under the resting pointer only when it draws the next frame, so a button that the
    // new width moved there, or away from there, starts to fade that late.
    for (let frame = 0; frame < 2; frame++) {
      await new Promise((resolve) => requestAnimationFrame(resolve))
    }
    // Colours fade to those of the theme. axe measures contrast on the colours as they are, so every fade is brought to
    // its end first, which shows the same as waiting for it. An animation without an end, such as a spinner, goes on. It
    // looks again each time, because an element that inherits its colour starts a fade of its own when the one above it
    // has changed.
    const fades = () =>
      document
        .getAnimations()
        .filter(
          (animation) =>
            animation.playState !== 'finished' &&
            Number.isFinite(animation.effect?.getComputedTiming().endTime),
        )
    for (let running = fades(); running.length > 0; running = fades()) {
      running.forEach((animation) => animation.finish())
    }
  }, theme)
}

// colourOf is the computed value of a token of style.css in the theme of the page.
export function colourOf(page: Page, token: string) {
  return page.evaluate((name) => {
    const probe = document.body.appendChild(document.createElement('div'))
    probe.style.color = `var(${name})`
    const { color } = getComputedStyle(probe)
    probe.remove()

    return color
  }, token)
}

// The rules a page is held to: levels A and AA of WCAG 2.0, 2.1 and 2.2, and what axe calls best practice.
const rules = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice']

// isCutOff says whether the element is in a table that is wider than its box at this width, and so scrolls in it.
function isCutOff(element: Locator) {
  return element.evaluate((target) => {
    const box = target.closest('.overflow-x-auto')

    return box !== null && box.scrollWidth > box.clientWidth
  })
}

// violationsOf says what axe finds wrong in the page, or in the part of it that the selector within names, such as an
// open dialog. It also gives every text whose contrast axe could not measure, such as one behind other content: axe
// reports that as incomplete, not as a violation, so it would pass without a word. axe does not notice a text behind an
// empty box. covered names the part that an open menu lies over, whose text nobody can read until the menu is closed.
//
// Three reasons are let through: an empty field has no text, the arrow of a select is an image that stands beside its
// text (themes.test.ts computes the contrast of these colours), and the columns of a table that scrolls by itself on a
// phone are cut off at the edge of its box. Where the table fits its box every text has to be measured, so a page with
// one is checked on a wide screen too.
export async function violationsOf(
  page: Page,
  { within, covered }: { within?: string; covered?: string } = {},
) {
  // The legacy mode runs the same rules in the page itself, without a blank page for each run, which takes longer than
  // the rules do. It leaves out frames of other origins, so it is right only as long as the application has no frame.
  expect(page.frames(), 'the legacy mode of axe does not look into every frame').toHaveLength(1)
  // axe stays in the page until the next load, so it is put there once and not again for every theme and width.
  const loaded = await page.evaluate(() => 'axe' in window)
  const axe = new AxeBuilder(loaded ? { page, axeSource: ';' } : { page })
    .withTags(rules)
    .setLegacyMode()
  if (within) {
    axe.include(within)
  }

  const { violations, incomplete } = await axe.analyze()

  const unmeasured: { rule: string; nodes: string[] }[] = []
  for (const node of incomplete
    .filter((result) => result.id === 'color-contrast')
    .flatMap((result) => result.nodes)) {
    const why = (node.any[0]?.data as { messageKey?: string } | null)?.messageKey
    const target = node.target.join(' ')
    const expected =
      why === 'emptyValue' ||
      (why === 'bgImage' &&
        (await page
          .locator(target)
          .evaluate((element) => element.matches('select.select-arrow')))) ||
      (why === 'elmPartiallyObscured' && (await isCutOff(page.locator(target)))) ||
      (why === 'bgOverlap' &&
        covered !== undefined &&
        (await page.locator(covered).locator(target).count()) > 0)
    if (!expected) {
      unmeasured.push({ rule: `color-contrast, not measured: ${why}`, nodes: [target] })
    }
  }

  return [
    ...violations.map((violation) => ({
      rule: violation.id,
      impact: violation.impact,
      nodes: violation.nodes.map((node) => node.target.join(' ')),
      help: violation.help,
    })),
    ...unmeasured,
  ]
}

// controlsOf are the controls that a finger presses. A radio button or a box to tick is pressed by its label.
export const controlsOf = (page: Page) =>
  page.locator('a:visible, button:visible, select:visible, textarea:visible, label:visible')

// expectToFit fails when the page is wider than the screen, or when one of the controls sticks out of it or is lower than
// the 44 pixels a finger needs.
export async function expectToFit(page: Page, width: number, controls = controlsOf(page)) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
  for (const control of await controls.all()) {
    const name = await control.evaluate((element) => element.textContent || element.outerHTML)
    const box = (await control.boundingBox())!
    expect(box.height, name).toBeGreaterThanOrEqual(44)
    expect(box.x + box.width, name).toBeLessThanOrEqual(width)
  }
}

// expectNoViolations fails with what axe finds wrong in either theme, in the whole page or in a part of it.
export async function expectNoViolations(page: Page, options: { within?: string } = {}) {
  for (const theme of themes) {
    await useTheme(page, theme)
    expect(await violationsOf(page, options), theme).toEqual([])
  }
}

// readZip returns the files of a ZIP archive, by name, as text. It follows the directory at the end of the archive, as
// any program that opens one does, and knows the two methods of compression that are in use: none and deflate.
export function readZip(archive: Buffer): Map<string, string> {
  const end = archive.lastIndexOf(Buffer.from('PK\x05\x06', 'latin1'))
  expect(end, 'the archive has no end of its directory').toBeGreaterThanOrEqual(0)
  const files = new Map<string, string>()
  let entry = archive.readUInt32LE(end + 16)
  for (let left = archive.readUInt16LE(end + 10); left > 0; left--) {
    const method = archive.readUInt16LE(entry + 10)
    expect([0, 8]).toContain(method)
    const size = archive.readUInt32LE(entry + 20)
    const nameLength = archive.readUInt16LE(entry + 28)
    const name = archive.toString('utf8', entry + 46, entry + 46 + nameLength)
    // The content follows the header of the file, whose name and extra field may differ in length from the directory's.
    const header = archive.readUInt32LE(entry + 42)
    const start =
      header + 30 + archive.readUInt16LE(header + 26) + archive.readUInt16LE(header + 28)
    const content = archive.subarray(start, start + size)
    files.set(name, (method === 8 ? inflateRawSync(content) : content).toString('utf8'))
    entry += 46 + nameLength + archive.readUInt16LE(entry + 30) + archive.readUInt16LE(entry + 32)
  }

  return files
}

// archive makes a ZIP archive of files, which are not compressed.
export function archive(files: Record<string, string | Buffer>) {
  const parts: Buffer[] = []
  const directory: Buffer[] = []
  let at = 0
  for (const [name, content] of Object.entries(files)) {
    const data = Buffer.from(content)
    const common = Buffer.alloc(26)
    common.writeUInt16LE(20, 0)
    common.writeUInt32LE(crc32(data), 10)
    common.writeUInt32LE(data.length, 14)
    common.writeUInt32LE(data.length, 18)
    common.writeUInt16LE(name.length, 22)
    const place = Buffer.alloc(14)
    place.writeUInt32LE(at, 10)
    const part = [Buffer.from('PK\x03\x04'), common, Buffer.from(name), data]
    directory.push(Buffer.from('PK\x01\x02\x14\x00'), common, place, Buffer.from(name))
    parts.push(...part)
    at += Buffer.concat(part).length
  }
  const listed = Buffer.concat(directory)
  const end = Buffer.alloc(18)
  end.writeUInt16LE(Object.keys(files).length, 4)
  end.writeUInt16LE(Object.keys(files).length, 6)
  end.writeUInt32LE(listed.length, 8)
  end.writeUInt32LE(at, 12)

  return Buffer.concat([...parts, listed, Buffer.from('PK\x05\x06'), end])
}

// inFolder says of everything in the folder what it is, when it was changed last and what it holds.
export function inFolder(root: string) {
  const found: Record<string, string> = {}
  for (const name of readdirSync(root, { encoding: 'utf8', recursive: true }).sort()) {
    const path = join(root, name)
    const { mode, mtimeNs } = lstatSync(path, { bigint: true })
    const holds = lstatSync(path).isFile()
      ? createHash('sha256').update(readFileSync(path)).digest('hex')
      : ''
    found[name] = `${mode} ${mtimeNs} ${holds}`
  }

  return found
}

// connectFolder connects the folder of that name in the one that the service has open, for the user of that name, or
// else for the signed-in one.
export async function connectFolder(page: Page, name: string, user?: string) {
  await page.goto('/settings/admin/libraries')
  await page.getByRole('button', { name: 'Connect a folder' }).click()
  const dialog = page.getByRole('dialog', { name: 'Connect a folder' })
  await dialog.getByRole('button', { name: 'Open' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await row.getByRole('button', { name: 'Choose' }).click()
  if (user) {
    const owner = dialog.getByRole('combobox', { name: 'Who sees it' })
    await owner.selectOption(
      (await owner.locator('option', { hasText: user }).getAttribute('value'))!,
    )
  }
  await dialog.getByRole('button', { name: 'Connect folder' }).click()
  await expect(dialog).toBeHidden()
}

// readAgain has the folder read anew, and waits until that is done.
export async function readAgain(page: Page, state = 'ready') {
  await page.goto('/settings/admin/libraries')
  const library = () =>
    page.evaluate(async () => (await (await fetch('/api/v1/admin/libraries')).json())[0])
  const before = await library()
  const answered = page.waitForResponse((response) => response.url().endsWith('/read'))
  await page.getByRole('button', { name: 'Read now' }).click()
  expect((await answered).ok()).toBe(true)
  // The state is still that of the reading before until this one starts.
  await expect(async () => {
    const now = await library()
    expect(now.state).toBe(state)
    expect([now.state, now.last_read_at]).not.toEqual([before.state, before.last_read_at])
  }).toPass()
}
