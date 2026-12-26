import { describe, expect, it } from 'vitest'

import { latestLoad } from './latestLoad'

// A request the test answers itself, in the order it chooses.
function pending() {
  let answer: (outcome: string) => void = () => {}
  const promise = new Promise<string>((resolve) => (answer = resolve))

  return { promise, answer }
}

// harness runs latestLoad over requests the test answers by hand; committed is what reached the page, in order.
function harness() {
  const requests: ReturnType<typeof pending>[] = []
  const committed: string[] = []
  const load = latestLoad(async () => {
    const request = pending()
    requests.push(request)
    const outcome = await request.promise

    return () => committed.push(outcome)
  })

  return { load, requests, committed }
}

describe('newest load', () => {
  it('commits the answer of a load that nothing overtook', async () => {
    const { load, requests, committed } = harness()

    const first = load()
    requests[0].answer('first')
    await first

    expect(committed).toEqual(['first'])
  })

  it('drops an older answer that arrives after the newer one, a success or a failure', async () => {
    for (const late of ['stale data', 'failure']) {
      const { load, requests, committed } = harness()

      const older = load()
      const newer = load()
      requests[1].answer('fresh data')
      await newer
      requests[0].answer(late)
      await older

      expect(committed).toEqual(['fresh data'])
    }
  })

  it('drops an older answer that arrives before the newer one', async () => {
    const { load, requests, committed } = harness()

    const older = load()
    const newer = load()
    requests[0].answer('failure')
    await Promise.resolve()
    expect(committed).toEqual([])
    requests[1].answer('fresh data')
    await Promise.all([older, newer])

    expect(committed).toEqual(['fresh data'])
  })

  it('lets an older load end only once the newest one is committed, so that the caller sees the final state', async () => {
    const { load, requests, committed } = harness()
    let olderEnded = false

    const older = load().then(() => (olderEnded = true))
    const newer = load()
    requests[0].answer('stale data')
    await Promise.resolve()
    await Promise.resolve()
    expect(olderEnded).toBe(false)

    requests[1].answer('fresh data')
    await Promise.all([older, newer])

    expect(olderEnded).toBe(true)
    expect(committed).toEqual(['fresh data'])
  })

  it('follows a chain of newer loads to the last', async () => {
    const { load, requests, committed } = harness()

    const first = load()
    const second = load()
    const third = load()
    requests[2].answer('third')
    requests[0].answer('first')
    requests[1].answer('second')
    await Promise.all([first, second, third])

    expect(committed).toEqual(['third'])
  })
})
