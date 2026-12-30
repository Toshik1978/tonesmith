import { describe, expect, it } from 'vitest'

import { problem, stubApi } from '../testing/apiStub'
import { createUnsorted } from './useUnsorted'

// The number beside To sort in the navigation (003/FR-015).

const answered = (total: number) =>
  Response.json({ items: [], next_cursor: null, total, libraries: 1 })

function withAnswers(...answers: (Response | Promise<Response>)[]) {
  const { client, fetch } = stubApi({ 'GET /api/v1/library/unsorted': () => answers.shift()! })

  return { unsorted: createUnsorted(), client, fetch }
}

describe('useUnsorted', () => {
  it('asks how much waits, without the items', async () => {
    const { unsorted, client, fetch } = withAnswers(answered(3))
    expect(unsorted.total.value).toBe(0)

    await unsorted.refresh(client)

    expect(unsorted.total.value).toBe(3)
    expect(new URL(fetch.mock.calls[0]![0].url).searchParams.get('limit')).toBe('1')
  })

  it('keeps the number it has when the server fails', async () => {
    const { unsorted, client } = withAnswers(answered(3), problem(500, 'internal_error'))
    await unsorted.refresh(client)

    await unsorted.refresh(client)

    expect(unsorted.total.value).toBe(3)
  })

  it('drops an answer that is older than what is known since', async () => {
    let late: (response: Response) => void = () => {}
    const { unsorted, client } = withAnswers(new Promise((resolve) => (late = resolve)))
    const asking = unsorted.refresh(client)

    unsorted.set(2)
    late(answered(3))
    await asking

    expect(unsorted.total.value).toBe(2)
  })
})
