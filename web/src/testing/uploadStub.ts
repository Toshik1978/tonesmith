import { flushPromises } from '@vue/test-utils'
import { vi } from 'vitest'

// Upload is a file that was sent with api/upload.ts, and what a test does with it.
export interface Upload {
  // request is the method, the path and the query, as "POST /api/v1/…?name=lead.gp".
  request: string
  headers: Headers
  file: unknown
  aborted: boolean
  // sent tells how many of 100 bytes have gone out.
  sent: (bytes: number) => Promise<void>
  answer: (response: Response) => Promise<void>
  // lose breaks the connection.
  lose: () => Promise<void>
}

// installUploadStub replaces XMLHttpRequest, which only sends files, by one that sends nothing. It returns the list of
// what was sent, which grows, and a function that takes the stub away.
export function installUploadStub() {
  const uploads: Upload[] = []

  class StubRequest {
    status = 0
    responseText = ''
    upload: { onprogress?: (event: object) => void } = {}
    onload?: () => void
    onerror?: () => void
    onabort?: () => void
    private request = ''
    private headers = new Headers()
    private answered = new Headers()
    private entry?: Upload

    open(method: string, url: string) {
      const { pathname, searchParams } = new URL(url)
      this.request = `${method} ${pathname}?${decodeURIComponent(searchParams.toString().replaceAll('+', ' '))}`
    }
    setRequestHeader(name: string, value: string) {
      this.headers.set(name, value)
    }
    getAllResponseHeaders() {
      return [...this.answered].map(([name, value]) => `${name}: ${value}\r\n`).join('')
    }
    abort() {
      this.entry!.aborted = true
      this.onabort?.()
    }
    send(file: unknown) {
      this.entry = {
        request: this.request,
        headers: this.headers,
        file,
        aborted: false,
        sent: async (bytes) => {
          this.upload.onprogress?.({ lengthComputable: true, loaded: bytes, total: 100 })
          await flushPromises()
        },
        answer: async (response) => {
          this.status = response.status
          this.answered = response.headers
          this.responseText = await response.text()
          this.onload?.()
          await flushPromises()
        },
        lose: async () => {
          this.onerror?.()
          await flushPromises()
        },
      }
      uploads.push(this.entry)
    }
  }
  vi.stubGlobal('XMLHttpRequest', StubRequest)

  return { uploads, restore: () => vi.unstubAllGlobals() }
}
