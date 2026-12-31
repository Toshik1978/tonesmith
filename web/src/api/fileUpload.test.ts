import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { problem, stubApi } from '../testing/apiStub'
import { installUploadStub, stubSongUploads } from '../testing/uploadStub'
import { fileUpload, type SendingState } from './fileUpload'

// A file goes to a song in parts, and goes on after a lost connection with what the service does not have.

const MB = 1_000_000
const lost = () => Promise.reject(new TypeError('no connection'))
const fileOf = (size: number) => new File([new Uint8Array(size)], 'lead.gp')

let stub: ReturnType<typeof installUploadStub>
let online = true
beforeEach(() => {
  stub = installUploadStub()
  online = true
  vi.spyOn(navigator, 'onLine', 'get').mockImplementation(() => online)
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})
afterEach(() => {
  stub.restore()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const wait = async (seconds: number) => {
  await vi.advanceTimersByTimeAsync(seconds * 1000)
  await flushPromises()
}

// begun has a file of size bytes on its way. server is what the service answers to all but a part, and what it was asked.
async function begun(size: number) {
  const { server, routes } = stubSongUploads('7')
  const { client } = stubApi(routes)
  const file = fileOf(size)
  const sending = fileUpload(client, { song: '7', library: 'lib-1' }, file)
  const shares: number[] = []
  const states: SendingState[] = []
  let controller = new AbortController()
  // send sends, and keeps the answer once it is there.
  const send = async () => {
    controller = new AbortController()
    const outcome: { answer?: Awaited<ReturnType<typeof sending.send>> } = {}
    void sending
      .send({
        signal: controller.signal,
        onProgress: (share) => shares.push(share),
        onState: (state) => states.push(state),
      })
      .then((answer) => (outcome.answer = answer))
    await flushPromises()

    return outcome
  }

  return {
    server,
    upload: server.state,
    sending,
    shares,
    states,
    send,
    abort: () => controller.abort(),
    outcome: await send(),
    last: () => stub.uploads.at(-1)!,
    // parts are the offset and the size of each part that was sent.
    parts: () =>
      stub.uploads.map(({ request, file: part }) => [
        Number(/^POST \/api\/v1\/song-uploads\/u1\/parts\?offset=(\d+)$/.exec(request)?.[1]),
        (part as Blob).size,
      ]),
  }
}

const song = { id: '7' }

describe('a file for a song', () => {
  it('sends a small file as one piece', async () => {
    const { outcome, server, upload, last, parts, shares, states } = await begun(9)

    expect(server.starts).toEqual([{ library_id: 'lib-1', name: 'lead.gp', size: 9 }])
    expect(parts()).toEqual([[0, 9]])
    await last().sent(100)
    expect(states).toEqual(['sending', 'adding'])
    await last().answer(upload(9, song))

    expect(outcome.answer).toMatchObject({ data: song })
    expect(shares.at(-1)).toBe(1)
    expect(server.asked).toEqual(['start'])
  })

  it('sends 50 MB as pieces of 20, 20 and 10 MB, each at its offset', async () => {
    const { outcome, upload, last, parts, shares } = await begun(50 * MB)

    await last().sent(50)
    expect(shares.at(-1)).toBe(0.2)
    await last().sent(100)
    await last().answer(upload(20 * MB))
    await last().sent(50)
    expect(shares.at(-1)).toBe(0.6)
    await last().answer(upload(40 * MB))
    await last().sent(100)
    await last().answer(upload(50 * MB, song))

    expect(parts()).toEqual([
      [0, 20 * MB],
      [20 * MB, 20 * MB],
      [40 * MB, 10 * MB],
    ])
    expect(shares).toEqual([...shares].sort((a, b) => a - b))
    expect(shares.at(-1)).toBe(1)
    expect(outcome.answer?.data).toEqual(song)
  })

  it('takes the size of a piece from the service', async () => {
    const { last, parts } = await begun(9)
    await last().answer(
      Response.json({ id: 'u1', size: 9, received: 3, part_bytes: 4 }, { status: 200 }),
    )

    expect(parts()).toEqual([
      [0, 9],
      [3, 4],
    ])
  })

  it('returns a refusal of the start at once', async () => {
    const page = await begun(9)
    await page.last().answer(page.upload(9, song))
    page.server.started = () => problem(404, 'not_found')
    const { answer } = await page.send()

    expect(answer).toMatchObject({ error: { code: 'not_found' }, response: { status: 404 } })
    expect(answer?.outcome).toBeUndefined()
    expect(stub.uploads).toHaveLength(1)
  })
})

describe('a lost connection', () => {
  it('goes on with what the service does not have', async () => {
    const { outcome, server, upload, last, parts, shares, states } = await begun(50 * MB)
    await last().answer(upload(20 * MB))
    await last().sent(50)
    server.found = () => upload(25 * MB)
    await last().lose()
    expect(states.at(-1)).toBe('lost')

    await wait(0)
    // An empty piece finds out whether the old request still has the turn.
    expect(server.asked).toEqual(['start', 'ask'])
    expect(parts().at(-1)).toEqual([25 * MB, 0])
    await last().answer(upload(25 * MB))
    expect(parts().at(-1)).toEqual([25 * MB, 20 * MB])
    expect(states.at(-1)).toBe('sending')

    await last().answer(upload(45 * MB))
    expect(parts().at(-1)).toEqual([45 * MB, 5 * MB])
    await last().answer(upload(50 * MB, song))
    expect(outcome.answer?.data).toEqual(song)
    expect(shares).toEqual([...shares].sort((a, b) => a - b))
  })

  it('tries again after 0, 1, 3, 5 and 10 seconds, then returns, and can be sent on', async () => {
    const { outcome, server, upload, last, parts, send } = await begun(50 * MB)
    await last().answer(upload(20 * MB))
    server.found = lost
    await last().lose()

    for (const [attempt, seconds] of [0, 1, 3, 5, 10].entries()) {
      if (seconds) {
        await wait(seconds - 0.1)
        expect(server.asked).toHaveLength(attempt + 1)
      }
      await wait(seconds && 0.1)
      expect(server.asked).toHaveLength(attempt + 2)
    }
    expect(outcome.answer).toEqual({})

    server.found = () => upload(20 * MB)
    const again = await send()
    await last().answer(upload(20 * MB))
    expect(parts().at(-1)).toEqual([20 * MB, 20 * MB])
    await last().answer(upload(40 * MB))
    await last().answer(upload(50 * MB, song))
    expect(again.answer?.data).toEqual(song)
    expect(server.asked.filter((asked) => asked === 'start')).toHaveLength(1)
  })

  it('begins the attempts anew with each byte that arrives', async () => {
    const { outcome, server, upload, last } = await begun(50 * MB)
    let received = 0
    server.found = () => upload(received)
    const breaks = async (seconds: number) => {
      await last().lose()
      await wait(seconds)
      expect(last().file).toHaveProperty('size', 0)
      await last().answer(upload(received))
    }
    for (const seconds of [0, 1, 3, 5]) {
      await breaks(seconds)
    }
    received = 1
    await breaks(10)
    for (const seconds of [0, 1, 3, 5, 10]) {
      await breaks(seconds)
    }
    expect(outcome.answer).toBeUndefined()
    await last().lose()
    expect(outcome.answer).toEqual({})
  })

  it('starts again when the start was lost', async () => {
    const page = await begun(9)
    await page.last().answer(page.upload(9, song))
    page.server.started = lost
    await page.send()
    page.server.started = () => page.upload(0)
    await wait(0)

    expect(page.server.asked).toEqual(['start', 'start', 'start'])
    expect(page.parts().at(-1)).toEqual([0, 9])
  })

  it('waits while the device is offline', async () => {
    const { server, last, states } = await begun(9)
    online = false
    await last().lose()
    await wait(60)
    expect(states.at(-1)).toBe('offline')
    expect(server.asked).toEqual(['start'])

    online = true
    window.dispatchEvent(new Event('online'))
    await wait(0)
    expect(server.asked).toEqual(['start', 'ask'])
    expect(states.at(-1)).toBe('lost')
  })

  it('waits also when the device goes offline during the last attempt', async () => {
    const { outcome, server, last, states } = await begun(9)
    server.found = lost
    await last().lose()
    await wait(18)
    server.found = () => {
      online = false

      return lost()
    }
    await wait(1)
    expect(server.asked.filter((asked) => asked === 'ask')).toHaveLength(5)
    await wait(60)
    expect(states.at(-1)).toBe('offline')
    expect(outcome.answer).toBeUndefined()

    online = true
    server.found = () => new Promise(() => {})
    window.dispatchEvent(new Event('online'))
    await wait(0)
    expect(server.asked.filter((asked) => asked === 'ask')).toHaveLength(6)
    expect(outcome.answer).toBeUndefined()
  })

  it('goes on after an answer of a proxy, and after a piece that did not arrive', async () => {
    const { outcome, server, upload, last } = await begun(9)
    await last().answer(new Response('<h1>502</h1>', { status: 502 }))
    await wait(0)
    await last().answer(upload(0))
    await last().answer(problem(400, 'invalid_request'))
    await wait(1)

    expect(server.asked).toEqual(['start', 'ask', 'ask'])
    expect(outcome.answer).toBeUndefined()
  })
})

describe('a piece that is out of turn', () => {
  it('is waited for as long as the old request has the turn', async () => {
    const { outcome, server, upload, last, parts, states } = await begun(50 * MB)
    await last().lose()
    await wait(0)
    // The service drops the old request after 30 seconds.
    for (let seconds = 0; seconds < 40; seconds += 2) {
      expect(parts().at(-1)).toEqual([0, 0])
      await last().answer(problem(409, 'upload_offset'))
      expect(states.at(-1)).toBe('lost')
      await wait(2)
    }
    expect(outcome.answer).toBeUndefined()

    // What came with the old request meanwhile is not sent again.
    server.found = () => upload(5 * MB)
    await last().answer(problem(409, 'upload_offset'))
    await wait(2)
    await last().answer(upload(5 * MB))
    expect(parts().at(-1)).toEqual([5 * MB, 20 * MB])
  })
})

describe('the answer to the last piece', () => {
  it('is asked for when it is lost', async () => {
    const { outcome, server, upload, last, parts, states } = await begun(9)
    await last().sent(100)
    server.found = () => upload(9)
    await last().lose()
    await wait(0)
    // It finishes a piece that broke off after its last byte.
    expect(parts().at(-1)).toEqual([9, 0])
    expect(states.at(-1)).toBe('adding')
    await last().answer(problem(409, 'upload_offset'))
    await wait(1.9)
    expect(server.asked).toEqual(['start', 'ask'])
    await wait(0.1)
    await last().answer(problem(409, 'upload_offset'))
    server.found = () => upload(9, song)
    await wait(2)

    expect(outcome.answer?.data).toEqual(song)
    expect(server.asked).toEqual(['start', 'ask', 'ask', 'ask'])
  })

  it('leaves open whether the file was added when the service stays away', async () => {
    const { outcome, server, last } = await begun(9)
    await last().sent(100)
    server.found = lost
    await last().lose()
    await wait(19)

    expect(outcome.answer).toEqual({ outcome: 'unknown' })
  })
})

describe('an upload that is forgotten after all of it has gone out', () => {
  const forgotten = () => problem(404, 'not_found')

  it('may have been added when the service is asked at once', async () => {
    const { outcome, server, last } = await begun(9)
    await last().sent(100)
    server.found = forgotten
    await last().lose()
    await wait(0)

    expect(outcome.answer).toMatchObject({ outcome: 'forgotten', response: { status: 404 } })
  })

  it('may have been added when the user tries again later', async () => {
    const { outcome, server, last, send } = await begun(9)
    await last().sent(100)
    server.found = lost
    await last().lose()
    await wait(19)
    expect(outcome.answer?.outcome).toBe('unknown')
    server.found = forgotten

    expect((await send()).answer?.outcome).toBe('forgotten')
  })

  it('was not added when the service had only a part of it', async () => {
    const { outcome, server, upload, last } = await begun(9)
    await last().sent(100)
    server.found = () => upload(5)
    await last().lose()
    await wait(0)
    await last().answer(forgotten())

    expect(outcome.answer?.outcome).toBe('gone')
  })

  it('may have been added when it is stopped then', async () => {
    const { server, last, abort, sending } = await begun(9)
    server.stopped = forgotten
    await last().sent(100)
    abort()

    expect(await sending.stop()).toBe(true)
  })
})

describe('a problem', () => {
  it.each([
    [401, 'unauthenticated', []],
    [409, 'library_not_writable', ['stop']],
    [413, 'request_too_large', ['stop']],
    [500, 'internal_error', ['stop']],
  ])('is returned at once, and the next try starts anew (%i)', async (status, code, stops) => {
    const { outcome, server, last, send, parts } = await begun(9)
    await last().answer(problem(status, code))

    expect(outcome.answer).toMatchObject({ error: { code }, response: { status } })
    expect(outcome.answer?.outcome).toBeUndefined()
    await send()
    expect(server.asked).toEqual(['start', ...stops, 'start'])
    expect(parts().at(-1)).toEqual([0, 9])
  })

  it.each([401, 413])('can come from a proxy (%i)', async (status) => {
    const { outcome, last } = await begun(9)
    await last().answer(new Response('<h1>No</h1>', { status }))

    expect(outcome.answer?.response?.status).toBe(status)
  })

  it('of the upload is found after a lost connection', async () => {
    const { outcome, server, last } = await begun(9)
    server.found = () => problem(409, 'library_not_writable')
    await last().lose()
    await wait(0)

    expect(outcome.answer?.error?.code).toBe('library_not_writable')
  })

  it('says that the upload is gone, and the next try starts anew after 404', async () => {
    const { outcome, server, last, send, shares } = await begun(9)
    await last().sent(50)
    await last().answer(problem(404, 'not_found'))
    expect(outcome.answer).toMatchObject({ outcome: 'gone', response: { status: 404 } })

    await send()
    expect(server.asked).toEqual(['start', 'start'])
    expect(shares.at(-1)).toBe(0)
  })
})

describe('stopping', () => {
  it('ends the request that runs, and the upload', async () => {
    const { server, last, abort, sending } = await begun(9)
    abort()
    expect(last().aborted).toBe(true)
    expect(await sending.stop()).toBe(false)
    expect(server.asked).toEqual(['start', 'stop'])

    // There is nothing to stop any more, and nothing is tried again.
    expect(await sending.stop()).toBe(false)
    await wait(60)
    expect(server.asked).toEqual(['start', 'stop'])
  })

  it('ends the waiting', async () => {
    const { server, last, abort, sending } = await begun(9)
    await last().lose()
    abort()
    await sending.stop()
    await wait(60)
    expect(server.asked).toEqual(['start', 'stop'])
  })

  it('ends an upload whose start is not answered yet', async () => {
    const page = await begun(9)
    await page.last().answer(page.upload(9, song))
    let release = () => {}
    page.server.started = () => new Promise((resolve) => (release = () => resolve(page.upload(0))))
    await page.send()
    page.abort()
    expect(await page.sending.stop()).toBe(false)
    release()
    await flushPromises()

    expect(page.server.asked).toEqual(['start', 'start', 'stop'])
    expect(stub.uploads).toHaveLength(1)
  })

  it('says that the file may have been added when it was complete', async () => {
    const { server, abort, sending } = await begun(9)
    server.stopped = () => problem(409, 'upload_finished')
    abort()

    expect(await sending.stop()).toBe(true)
  })

  it.each([
    [50, false],
    [100, true],
  ])('without an answer depends on what has gone out (%i %%)', async (sent, mayBeAdded) => {
    const { server, last, abort, sending } = await begun(9)
    server.stopped = lost
    await last().sent(sent)
    abort()

    expect(await sending.stop()).toBe(mayBeAdded)
  })
})
