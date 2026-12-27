import { afterEach, expect, it, vi } from 'vitest'

import { saveDownload } from './downloads'

// A file is saved under the name that the server gives it, or under one of the page when it gives none.

// withObjectURLs is URL with the object URLs that jsdom lacks, which a download makes.
const withObjectURLs = () =>
  class extends URL {
    static override createObjectURL = () => 'blob:made-up'
    static override revokeObjectURL = () => undefined
  }

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it.each([
  ['attachment; filename=export.zip', 'export.zip'],
  ['attachment; filename="my export.zip"', 'my export.zip'],
  ['attachment', 'fallback.zip'],
])('saves a file sent with %s as %s', (disposition, name) => {
  const saved: string[] = []
  vi.stubGlobal('URL', withObjectURLs())
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    saved.push(this.download)
  })

  saveDownload(
    new Blob(['made up']),
    new Response(null, { headers: { 'content-disposition': disposition } }),
    'fallback.zip',
  )

  expect(saved).toEqual([name])
})

// A browser may read the file only after the click has returned.
it('keeps the object URL for a while after the click, then releases it', () => {
  vi.useFakeTimers()
  const revoke = vi.fn()
  vi.stubGlobal(
    'URL',
    class extends withObjectURLs() {
      static override revokeObjectURL = revoke
    },
  )
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

  saveDownload(new Blob(['made up']), new Response(null), 'fallback.zip')
  vi.advanceTimersByTime(1000)
  expect(revoke).not.toHaveBeenCalled()

  vi.runAllTimers()
  expect(revoke).toHaveBeenCalledWith('blob:made-up')
  vi.useRealTimers()
})
