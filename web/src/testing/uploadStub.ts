import { flushPromises } from '@vue/test-utils'
import { vi } from 'vitest'

import type { components } from '../api/schema'

// Upload is a file, or a part of one, that was sent with api/upload.ts, and what a test does with it.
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

type Answer = () => Response | Promise<Response>

// stubSongUploads answers what a page asks the service of an upload to song, but for the parts, which installUploadStub
// takes. routes are for stubApi. asked is what the page asked, in order, and starts what it said at each start.
export function stubSongUploads(song: string) {
  const stub = {
    asked: [] as ('start' | 'ask' | 'stop')[],
    starts: [] as components['schemas']['SongUploadStart'][],
    // state answers how far the upload is, with the song once the file is with it.
    state: (received: number, added?: object) =>
      Response.json({
        id: 'u1',
        size: stub.starts.at(-1)!.size,
        received,
        part_bytes: 20_000_000,
        song: added,
      }),
    started: (() => stub.state(0)) as Answer,
    found: (() => stub.state(0)) as Answer,
    stopped: (() => new Response(null, { status: 204 })) as Answer,
  }
  const routes = {
    [`POST /api/v1/songs/${song}/files`]: async (request: Request) => {
      stub.asked.push('start')
      stub.starts.push(await request.json())

      return stub.started()
    },
    'GET /api/v1/song-uploads/u1': () => {
      stub.asked.push('ask')

      return stub.found()
    },
    'DELETE /api/v1/song-uploads/u1': () => {
      stub.asked.push('stop')

      return stub.stopped()
    },
  }

  return { server: stub, routes }
}
