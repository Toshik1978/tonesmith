import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'

import { apiKey } from '../../api/client'
import { type OpenableFile, provideFilePlayer } from '../../composables/useFilePlayer'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { problem, stubApi } from '../../testing/apiStub'
import { installMediaStub } from '../../testing/mediaStub'
import FileControls from './FileControls.vue'
import MediaPlayer from './MediaPlayer.vue'

// What the page says when a file that is opened or downloaded is not there (003/US3, "A file disappears between the
// search and the tap"). How the controls look and what they lead to is tested with the pages that show them.

const pdf: OpenableFile = { id: 'sheet', name: 'Sheet.pdf', opens_as: 'pdf' }
const tab: OpenableFile = { id: 'tab', name: 'Riff.gp', opens_as: 'download' }
const track: OpenableFile = { id: 'track', name: 'Slow.mp3', opens_as: 'audio' }

const missing = (name: string) =>
  `${name} is missing: it is gone from its folder, or the folder is out of reach. Check the folder, or try again later.`

enableAutoUnmount(afterEach)

function show(
  file: OpenableFile,
  respond: () => Response | Promise<Response>,
  component: typeof FileControls | typeof MediaPlayer = FileControls,
) {
  const { client, fetch } = stubApi({
    [`GET /api/v1/library/files/${file.id}/content`]: respond,
  })
  const toasts = createToasts()
  const page = defineComponent(() => {
    provideFilePlayer(() => null)

    // jsdom cannot follow a link. That the page lets the browser do it is seen in stopped.
    return () => h('div', { onClick: follow, onAuxclick: follow }, h(component, { file }))
  })
  const stopped: boolean[] = []
  const follow = (event: Event) => {
    stopped.push(event.defaultPrevented)
    event.preventDefault()
  }
  const wrapper = mount(page, {
    attachTo: document.body,
    global: { provide: { [apiKey as symbol]: client, [toastsKey as symbol]: toasts } },
  })
  const said = () => toasts.items.value.map(({ kind, message }) => ({ kind, message }))

  return { wrapper, fetch, said, stopped }
}

const gone = () => problem(404, 'file_missing')

describe('a file that is opened or downloaded', () => {
  it.each([
    ['a PDF that is opened', pdf, 'Open Sheet.pdf in a new tab'],
    ['the download beside a PDF', pdf, 'Download Sheet.pdf'],
    ['a file that is only downloaded', tab, 'Download Riff.gp'],
    ['the download beside a track', track, 'Download Slow.mp3'],
  ])('is said to be missing: %s', async (_, file, label) => {
    const { wrapper, fetch, said, stopped } = show(file, gone)

    await wrapper.get(`a[aria-label="${label}"]`).trigger('click')
    await flushPromises()

    expect(said()).toEqual([{ kind: 'error', message: missing(file.name) }])
    // The link stays a link, and the question beside it is for one byte that nothing keeps.
    expect(stopped).toEqual([false])
    expect(fetch).toHaveBeenCalledTimes(1)
    const request = fetch.mock.calls[0]![0]
    expect(request.headers.get('range')).toBe('bytes=0-0')
    expect(request.cache).toBe('no-store')
  })

  it('is said to be missing when it is downloaded from the player', async () => {
    const media = installMediaStub()
    try {
      const { wrapper, said } = show(track, gone, MediaPlayer)

      await wrapper.get('a[aria-label="Download Slow.mp3"]').trigger('click')
      await flushPromises()

      expect(said()).toEqual([{ kind: 'error', message: missing('Slow.mp3') }])
      wrapper.unmount()
    } finally {
      media.restore()
    }
  })

  it('is asked for with the middle button, which opens a tab, and not with the secondary one', async () => {
    const { wrapper, fetch, said } = show(pdf, gone)
    const link = wrapper.get('a[target="_blank"]')

    await link.trigger('auxclick', { button: 2 })
    await flushPromises()
    expect(fetch).not.toHaveBeenCalled()

    await link.trigger('auxclick', { button: 1 })
    await flushPromises()
    expect(said()).toHaveLength(1)
  })

  it.each<[string, () => Response | Promise<Response>]>([
    ['the file is there', () => new Response('%', { status: 206 })],
    ['the file is empty', () => new Response('', { status: 200 })],
    ['the user may not see it', () => problem(404, 'not_found')],
    ['the session has ended', () => problem(401, 'unauthenticated')],
    ['the server fails', () => problem(500, 'internal_error')],
    ['the server does not answer', () => Promise.reject(new TypeError('no connection'))],
  ])('says nothing when %s', async (_, respond) => {
    const { wrapper, fetch, said } = show(tab, respond)

    await wrapper.get('a').trigger('click')
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
    await flushPromises()

    expect(said()).toEqual([])
  })
})
