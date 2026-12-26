// Renders the icons in web/public from the two drawings: docs/assets/logo.svg (the full artwork) and
// web/public/icon.svg (the simplified one for small sizes). Run it with `task generate:icons` and commit the result;
// it is not part of the build, because the bytes of a PNG change with the version of Chromium. Every image is rendered
// and checked first and the files are written last, so a failed run leaves web/public as it was.
//
// Chromium of @playwright/test, the browser of the end-to-end tests, does the drawing, so there is no further
// dependency.
import { chromium } from '@playwright/test'
import { Buffer } from 'node:buffer'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import process from 'node:process'
import { fileURLToPath } from 'node:url'

const fromHere = (path) => fileURLToPath(new URL(path, import.meta.url))
const logoPath = fromHere('../../docs/assets/logo.svg')
const iconPath = fromHere('../public/icon.svg')
const publicDir = fromHere('../public/')

// The corner radius of the tile in logo.svg. A system rounds the corners of the apple-touch icon and a launcher cuts
// the maskable one, so those two are drawn with square corners and an opaque background.
const tileRadius = 'rx="120"'
const glyphId = 'id="ts-logo-glyph"'
// A launcher may cut everything outside a circle of 80 % of the width; the drawing shrinks to 85 % so that its
// farthest points stay inside.
const maskableScale = 0.85
// The radius of that circle, as a share of the width.
const safeRadius = 0.4

function occurrences(text, part) {
  return text.split(part).length - 1
}

function logoWithSquareCorners(logo) {
  if (occurrences(logo, tileRadius) !== 2) {
    throw new Error(
      `docs/assets/logo.svg must hold ${tileRadius} exactly twice (the tile and its glow)`,
    )
  }

  return logo.replaceAll(tileRadius, 'rx="0"')
}

function maskable(logo) {
  if (occurrences(logo, glyphId) !== 1) {
    throw new Error(`docs/assets/logo.svg must hold ${glyphId} exactly once`)
  }

  const about = `translate(256 256) scale(${maskableScale}) translate(-256 -256)`

  return logoWithSquareCorners(logo).replace(glyphId, `${glyphId} transform="${about}"`)
}

// favicon.ico is the ICO header of one image of 32 bits followed by that image as a PNG.
function ico(png) {
  const header = Buffer.alloc(22)
  header.writeUInt16LE(0, 0) // reserved
  header.writeUInt16LE(1, 2) // type: icon
  header.writeUInt16LE(1, 4) // one image
  header.writeUInt8(32, 6) // width
  header.writeUInt8(32, 7) // height
  // colour count and reserved stay 0 (bytes 8 and 9)
  header.writeUInt16LE(1, 10) // colour planes
  header.writeUInt16LE(32, 12) // bits per pixel
  header.writeUInt32LE(png.length, 14)
  header.writeUInt32LE(22, 18) // the image follows the header

  return Buffer.concat([header, png])
}

// render draws the SVG text svg in a page of size x size px and returns the screenshot, with or without a background.
async function render(browser, svg, size, transparent) {
  const page = await browser.newPage({
    viewport: { width: size, height: size },
    deviceScaleFactor: 1,
  })
  try {
    const source = `data:image/svg+xml;base64,${Buffer.from(svg).toString('base64')}`
    await page.setContent(
      `<!doctype html><body style="margin:0"><img src="${source}" width="${size}" height="${size}" style="display:block">`,
    )
    await page.waitForFunction(
      () => document.images[0].complete && document.images[0].naturalWidth > 0,
    )

    return await page.screenshot({ type: 'png', omitBackground: transparent })
  } finally {
    await page.close()
  }
}

// farthestDrawing returns how far from the centre, as a share of the width, the drawing of a maskable icon reaches.
// The drawing is every pixel that differs visibly (by more than 8 of 255 in a channel, which leaves out the dither of
// the gradient and the faintest tail of a shadow) from the same tile with the glyph hidden.
async function farthestDrawing(browser, icon, bare) {
  const page = await browser.newPage()
  try {
    return await page.evaluate(
      async ([withGlyph, withoutGlyph]) => {
        async function pixels(source) {
          const image = new Image()
          image.src = `data:image/png;base64,${source}`
          await image.decode()
          const canvas = new OffscreenCanvas(image.width, image.height)
          const context = canvas.getContext('2d')
          context.drawImage(image, 0, 0)

          return {
            size: image.width,
            data: context.getImageData(0, 0, image.width, image.height).data,
          }
        }

        const [a, b] = await Promise.all([pixels(withGlyph), pixels(withoutGlyph)])
        let farthest = 0
        for (let y = 0; y < a.size; y++) {
          for (let x = 0; x < a.size; x++) {
            const at = (y * a.size + x) * 4
            const differs = [0, 1, 2].some(
              (channel) => Math.abs(a.data[at + channel] - b.data[at + channel]) > 8,
            )
            if (differs) {
              farthest = Math.max(farthest, Math.hypot(x + 0.5 - a.size / 2, y + 0.5 - a.size / 2))
            }
          }
        }

        return farthest / a.size
      },
      [icon.toString('base64'), bare.toString('base64')],
    )
  } finally {
    await page.close()
  }
}

async function main() {
  const logo = readFileSync(logoPath, 'utf8')
  const icon = readFileSync(iconPath, 'utf8')
  const opaque = logoWithSquareCorners(logo)
  const square = maskable(logo)

  // Every image is rendered and checked before the first file is written: a failure leaves web/public as it was,
  // not a set in which some icons come from the new drawing and some from the old.
  const files = []
  const browser = await chromium.launch()
  try {
    // name, drawing, size in px, transparent background
    const outputs = [
      ['favicon.ico', icon, 32, true],
      ['icon-192.png', logo, 192, true],
      ['icon-512.png', logo, 512, true],
      ['apple-touch-icon.png', opaque, 180, false],
      ['icon-maskable-512.png', square, 512, false],
    ]
    for (const [name, svg, size, transparent] of outputs) {
      const png = await render(browser, svg, size, transparent)
      if (name.includes('maskable')) {
        const bare = await render(
          browser,
          svg.replace(glyphId, `${glyphId} display="none"`),
          size,
          transparent,
        )
        const reach = await farthestDrawing(browser, png, bare)
        if (reach > safeRadius) {
          throw new Error(
            `the drawing of ${name} reaches ${reach.toFixed(3)} of the width from the centre, over ${safeRadius}`,
          )
        }
        console.log(
          `${name}: the drawing reaches ${reach.toFixed(3)} of the width from the centre (limit ${safeRadius})`,
        )
      }
      files.push([name, name.endsWith('.ico') ? ico(png) : png])
    }
  } finally {
    await browser.close()
  }

  mkdirSync(publicDir, { recursive: true })
  for (const [name, bytes] of files) {
    writeFileSync(`${publicDir}${name}`, bytes)
    console.log(`${name}: ${bytes.length} bytes`)
  }
}

main().catch((error) => {
  console.error(`generate-icons: ${error.message}`)
  process.exit(1)
})
