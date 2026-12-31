import { ask, type PageAnswer } from '../composables/pageRequest'
import type { ApiClient } from './client'
import type { components } from './schema'
import { asUpload } from './upload'

type Song = components['schemas']['Song']

// SendingState is what a file is waiting for: its pieces go out; the service adds it; a lost connection is tried again;
// the device is offline.
export type SendingState = 'sending' | 'adding' | 'lost' | 'offline'

// FileAnswer is what came of sending a file. Without a response the connection was lost. The outcome is gone when the
// service does not know the upload any more. When all of the file has gone out it may have been added: the outcome is
// forgotten when the service does not know the upload any more then, and unknown when it does not answer.
export interface FileAnswer extends PageAnswer<Song> {
  outcome?: 'gone' | 'forgotten' | 'unknown'
}

// Upload is what the service says of a file on its way.
type Upload = components['schemas']['SongUpload']

// Sending is what one call of send was given.
interface Sending {
  signal: AbortSignal
  onProgress: (share: number) => void
  onState: (state: SendingState) => void
}

// The seconds before each attempt after a lost connection. The first byte that arrives begins them anew.
const waits = [0, 1, 3, 5, 10]
// The seconds before the service is asked again while an earlier request has the turn, or the file is being added.
const turnWait = 2
// The milliseconds that the service has to answer that an upload is stopped.
const stopTimeout = 10_000

// fileUpload is one file on its way to a song. send sends what the service does not have yet, and can be called again
// after it failed: after a lost connection it goes on, after anything else it starts anew. stop ends the upload, once
// the signal of send is aborted, and tells whether the file may have been added all the same.
//
// After a lost connection nobody knows what arrived, and the old request can have the turn at the service until that
// notices the loss, which takes up to 30 seconds. A piece would be refused then, and as the service does not read it, a
// browser can take the refusal for one more lost connection. So the service is asked how much it has, and gets an empty
// piece there: its refusal always arrives, and is waited for without an end, as the service sets one. When all of the
// file is there, the same empty piece finishes it.
export function fileUpload(api: ApiClient, to: { song: string; library: string }, file: File) {
  let id = ''
  let partBytes = 0
  let received = 0
  // How much has gone out, from 0 to 1, and whether that is all, as far as is known.
  let share = 0
  let isAllOut = false
  let next: 'start' | 'ask' | 'probe' | 'part' = 'start'
  let starting: Promise<unknown> = Promise.resolve()
  // How many connections were lost since something arrived.
  let failed = 0

  // start is not ended with the sending: without its answer nobody could stop the upload.
  async function start() {
    share = 0
    isAllOut = false
    const answer = await ask(() =>
      api.POST('/api/v1/songs/{id}/files', {
        params: { path: { id: to.song } },
        body: { library_id: to.library, name: file.name, size: file.size },
      }),
    )
    id = answer.data?.id ?? ''

    return answer
  }

  const path = () => ({ id })

  const sendPart = (part: Blob, signal: AbortSignal, onProgress: (sent: number) => void) =>
    ask(() =>
      api.POST('/api/v1/song-uploads/{id}/parts', {
        params: { path: path(), query: { offset: received } },
        ...asUpload(part, { signal, onProgress }),
      }),
    )

  // forget makes the next request a start.
  function forget() {
    id = ''
    next = 'start'
  }

  async function discard(): Promise<PageAnswer<unknown>> {
    if (!id) {
      return {}
    }
    const params = { path: path() }
    forget()

    return ask(() =>
      api.DELETE('/api/v1/song-uploads/{id}', { params, signal: AbortSignal.timeout(stopTimeout) }),
    )
  }

  // sendNext sends the piece that begins where the service is.
  function sendNext({ signal, onProgress, onState }: Sending) {
    const offset = received
    const part = file.slice(offset, offset + partBytes)
    onState('sending')

    return sendPart(part, signal, (sent) => {
      share = Math.max(share, (offset + sent * part.size) / file.size)
      onProgress(share)
      if (sent === 1 && offset + part.size === file.size) {
        isAllOut = true
        onState('adding')
      }
    })
  }

  // request makes the request that is next.
  function request(sending: Sending): Promise<PageAnswer<Upload>> {
    const { signal, onProgress } = sending
    switch (next) {
      case 'start': {
        const started = start()
        starting = started
        onProgress(share)

        return started
      }
      case 'ask':
        return ask(() => api.GET('/api/v1/song-uploads/{id}', { params: { path: path() }, signal }))
      case 'probe':
        return sendPart(new Blob(), signal, () => {})
      case 'part':
        return sendNext(sending)
    }
  }

  // The functions below are what an answer can mean. All but isRefusal return what came of the file, or nothing when the
  // sending goes on.

  // arrived notes how far the file is.
  function arrived(upload: Upload, response: Response | undefined, { onState }: Sending) {
    if (upload.song) {
      forget()

      return { data: upload.song, response }
    }

    if (upload.received > received) {
      failed = 0
    }
    received = upload.received
    partBytes = upload.part_bytes
    isAllOut = received === file.size
    next = next === 'ask' ? 'probe' : 'part'
    if (isAllOut) {
      onState('adding')
    }

    return undefined
  }

  // outOfTurn waits while an earlier request has the turn, or the file is being added.
  async function outOfTurn({ signal, onState }: Sending): Promise<undefined> {
    next = 'ask'
    onState(isAllOut ? 'adding' : 'lost')
    await pause(turnWait, signal, onState)
  }

  // isRefusal tells a refusal from a lost connection. A piece that did not arrive completely is as a lost connection,
  // and so is the answer of a proxy, unless it is that the login has ended or that the piece is too large.
  function isRefusal({ error, response }: PageAnswer<Upload>): boolean {
    const didNotArrive = next === 'part' && error?.code === 'invalid_request'

    return Boolean(error?.code && !didNotArrive) || [401, 413].includes(response?.status ?? 0)
  }

  // refused ends the upload.
  function refused({ error, response }: PageAnswer<Upload>): FileAnswer {
    if (id && response?.status === 404) {
      forget()

      return { error, response, outcome: isAllOut ? 'forgotten' : 'gone' }
    }

    if (response?.status === 401) {
      forget()
    } else {
      // A failed upload has ended, but one that a proxy refused has not.
      void discard()
    }

    return { error, response }
  }

  // lost waits for the next attempt, and gives up after the last one.
  async function lost({ signal, onState }: Sending): Promise<FileAnswer | undefined> {
    next = id ? 'ask' : 'start'
    const seconds = waits[failed++]
    if (seconds === undefined && navigator.onLine) {
      return isAllOut ? { outcome: 'unknown' } : {}
    }

    onState('lost')
    if (await pause(seconds ?? 0, signal, onState)) {
      failed = 0
    }

    return undefined
  }

  function outcomeOf(answer: PageAnswer<Upload>, sending: Sending) {
    if (answer.data) {
      return arrived(answer.data, answer.response, sending)
    }
    if (answer.error?.code === 'upload_offset') {
      return outOfTurn(sending)
    }

    return isRefusal(answer) ? refused(answer) : lost(sending)
  }

  // goOn makes one request after the other, each when the answer to the one before is there, until something came of the
  // file or the sending is aborted.
  async function goOn(sending: Sending): Promise<FileAnswer> {
    if (sending.signal.aborted) {
      return {}
    }
    const answer = await request(sending)
    if (sending.signal.aborted) {
      return {}
    }

    return (await outcomeOf(answer, sending)) ?? goOn(sending)
  }

  function send({
    signal,
    onProgress,
    onState = () => {},
  }: Pick<Sending, 'signal' | 'onProgress'> & Partial<Sending>): Promise<FileAnswer> {
    failed = 0

    return goOn({ signal, onProgress, onState })
  }

  async function stop(): Promise<boolean> {
    if (!id) {
      void starting.then(discard)

      return false
    }
    const { error, response } = await discard()

    // Only the service can say that a file which has gone out was not added.
    return error?.code === 'upload_finished' || (isAllOut && !response?.ok)
  }

  return { send, stop }
}

// pause waits for some seconds, and then until the device is online. It tells whether the device was offline. The end of
// the signal ends it.
async function pause(
  seconds: number,
  signal: AbortSignal,
  onState: (state: SendingState) => void,
): Promise<boolean> {
  if (navigator.onLine) {
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, seconds * 1000)
      const end = () => {
        clearTimeout(timer)
        resolve()
      }
      signal.addEventListener('abort', end, { once: true })
    })
  }
  if (navigator.onLine || signal.aborted) {
    return false
  }

  onState('offline')
  await new Promise<void>((resolve) => {
    window.addEventListener('online', () => resolve(), { once: true, signal })
    signal.addEventListener('abort', () => resolve(), { once: true })
  })
  if (!signal.aborted) {
    onState('lost')
  }

  return true
}
