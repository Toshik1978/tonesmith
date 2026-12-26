import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Vitest runs from the web directory.
const published = (name: string) => readFileSync(resolve('public', name))
const index = new DOMParser().parseFromString(
  readFileSync(resolve('index.html'), 'utf8'),
  'text/html',
)

// The header of a PNG says its size and whether it has transparency (colour type 6) or not (2).
function png(data: Buffer) {
  expect(data.subarray(0, 8)).toEqual(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]))

  return { width: data.readUInt32BE(16), height: data.readUInt32BE(20), colourType: data[25] }
}

describe('icons', () => {
  it.each([
    ['apple-touch-icon.png', 180, 2],
    ['icon-192.png', 192, 6],
    ['icon-512.png', 512, 6],
    ['icon-maskable-512.png', 512, 2],
  ])('%s is %i px square', (name, size, colourType) => {
    expect(png(published(name))).toEqual({ width: size, height: size, colourType })
  })

  it('favicon.ico holds one 32 px image', () => {
    const icon = published('favicon.ico')
    expect([...icon.subarray(0, 8)]).toEqual([0, 0, 1, 0, 1, 0, 32, 32])
    expect(png(icon.subarray(icon.readUInt32LE(18)))).toMatchObject({ width: 32, height: 32 })
  })

  it('every icon and the manifest that index.html links to is published', () => {
    const links = [...index.querySelectorAll('link[href]')].map((link) =>
      link.getAttribute('href')!,
    )
    expect(links).toEqual([
      '/favicon.ico',
      '/icon.svg',
      '/apple-touch-icon.png',
      '/site.webmanifest',
    ])
    expect(links.filter((link) => !existsSync(resolve(`public${link}`)))).toEqual([])
  })

  // Without it the browser asks for the manifest without cookies, and a login in front of the service, such as
  // Cloudflare Access, answers with a redirect to its own page.
  it('the manifest is fetched with cookies', () => {
    expect(index.querySelector('link[rel="manifest"]')!.getAttribute('crossorigin')).toBe(
      'use-credentials',
    )
  })

  it('the manifest names the application and icons that are published', () => {
    const manifest = JSON.parse(published('site.webmanifest').toString())
    expect(manifest).toMatchObject({ name: 'ToneSmith', short_name: 'ToneSmith', start_url: '/' })
    expect(manifest.icons.map((icon: { src: string }) => icon.src)).toEqual([
      '/icon-192.png',
      '/icon-512.png',
      '/icon-maskable-512.png',
    ])
  })
})
