import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { problem, stubApi } from '../testing/apiStub'
import { installUploadStub } from '../testing/uploadStub'
import { expectedUser, expectedUserHeader } from './expectedUser'
import { asUpload } from './upload'

// A file is sent by the client of the API like any other request, and says how much of it has gone out.

let stub: ReturnType<typeof installUploadStub>
beforeEach(() => {
  stub = installUploadStub()
})
afterEach(() => stub.restore())

const file = new File(['made up'], 'lead & rhythm.gp')
const user = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10'

async function sending({ signal = new AbortController().signal } = {}) {
  const { client, fetch } = stubApi({})
  const otherUser = vi.fn()
  client.use(expectedUser(() => user, otherUser))
  const onProgress = vi.fn()
  const answer = client.POST('/api/v1/songs/{id}/files', {
    params: { path: { id: '7' }, query: { library_id: 'a', name: file.name } },
    ...asUpload(file, { signal, onProgress }),
  })
  // A refusal is looked at later.
  answer.catch(() => {})
  await vi.waitFor(() => expect(stub.uploads.length + Number(signal.aborted)).toBeGreaterThan(0))

  return { answer, fetch, otherUser, onProgress, upload: stub.uploads[0]! }
}

describe('a file that is sent', () => {
  it('goes to the address of the client as it is, with the headers of every request', async () => {
    const { upload, fetch } = await sending()

    expect(upload.request).toBe('POST /api/v1/songs/7/files?library_id=a&name=lead & rhythm.gp')
    expect(upload.file).toBe(file)
    expect(upload.headers.get('content-type')).toBe('application/octet-stream')
    expect(upload.headers.get('x-requested-with')).toBe('XMLHttpRequest')
    expect(upload.headers.get(expectedUserHeader)).toBe(user)
    expect(fetch).not.toHaveBeenCalled()
  })

  it('says how much of it has gone out, and brings the answer', async () => {
    const { upload, answer, onProgress } = await sending()

    await upload.sent(25)
    expect(onProgress).toHaveBeenLastCalledWith(0.25)

    await upload.answer(Response.json({ id: '7' }, { status: 201 }))
    const { data, response } = await answer
    expect(data).toEqual({ id: '7' })
    expect(response.status).toBe(201)
  })

  it('brings a refusal with its headers through what the client does with one', async () => {
    const { upload, answer, otherUser } = await sending()

    await upload.answer(problem(409, 'other_user_signed_in'))

    const { error, response } = await answer
    expect(error).toMatchObject({ code: 'other_user_signed_in' })
    expect(response.headers.get('content-type')).toBe('application/problem+json')
    expect(otherUser).toHaveBeenCalledOnce()
  })

  it('fails when the connection breaks', async () => {
    const { upload, answer } = await sending()
    await upload.lose()

    await expect(answer).rejects.toThrow()
  })

  it('ends when it is aborted, and does not start afterwards', async () => {
    const controller = new AbortController()
    const { upload, answer } = await sending({ signal: controller.signal })
    controller.abort()
    await expect(answer).rejects.toThrow()
    expect(upload.aborted).toBe(true)

    const late = await sending({ signal: controller.signal })
    await expect(late.answer).rejects.toThrow()
    expect(stub.uploads).toHaveLength(1)
  })
})
