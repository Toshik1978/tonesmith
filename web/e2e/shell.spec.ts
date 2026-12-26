import { expect, test } from '@playwright/test'

import { expectNoViolations, expectToFit } from './helpers'

const publicURL = process.env.TONESMITH_PUBLIC_URL!

const pages = [
  { path: '/', heading: 'Nothing here yet' },
  { path: '/no/such/page', heading: 'Page not found' },
]

for (const { path, heading } of pages) {
  for (const width of [360, 1280]) {
    test(`${path} fits ${width} px and is accessible in both themes, with the menu closed and open`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 800 })
      await page.goto(path)
      await expect(page.getByRole('heading', { name: heading })).toBeVisible()
      await expectToFit(page, width)
      await expectNoViolations(page)

      await page.getByRole('button', { name: 'Menu' }).click()
      await expect(page.locator('[data-menu]')).toContainText('Version')
      await expectToFit(page, width)
      await expectNoViolations(page, { within: 'header' })
    })
  }
}

test('switches the theme from the menu, which is remembered', async ({ page }) => {
  await page.goto('/')
  const root = page.locator('html')
  await expect(root).not.toHaveAttribute('data-theme')

  await page.getByRole('button', { name: 'Menu' }).click()
  await page.getByRole('radio', { name: 'Dark' }).check()
  await expect(root).toHaveAttribute('data-theme', 'tonesmith-dark')

  await page.reload()
  await expect(root).toHaveAttribute('data-theme', 'tonesmith-dark')
})

test('closes the menu with Escape and when the keyboard focus leaves it', async ({ page }) => {
  await page.goto('/')
  const button = page.getByRole('button', { name: 'Menu' })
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

  const reports: string[] = []
  page.on('console', (message) => {
    if (/content security policy/i.test(message.text())) {
      reports.push(message.text())
    }
  })
  // A violation is an event of the document; the listener is in place before the page's own scripts run.
  await page.addInitScript(() => {
    const found: string[] = ((window as unknown as { violations?: string[] }).violations = [])
    document.addEventListener('securitypolicyviolation', (event) => {
      found.push(`${event.violatedDirective}: ${event.blockedURI}`)
    })
  })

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

  expect(
    await page.evaluate(() => (window as unknown as { violations: string[] }).violations),
  ).toEqual([])
  expect(reports).toEqual([])
})
