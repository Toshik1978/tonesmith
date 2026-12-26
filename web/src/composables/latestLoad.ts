// latestLoad makes the load of a page safe to start while another is still running, as when the user asks for another
// try while the reload after an action is pending. Both write the same data and the same error, and the answer that
// arrives last wins even when it is the older one: a late failure would put its message over fresh data, and late
// stale data would replace newer. Only the newest load may change what the page shows.
//
// request asks the server and, once it is answered, returns what to do with the answer: a function that writes the
// data, the error and the loaded state. It runs only if no newer load was started meanwhile; the answer of an older load
// is dropped, a success as well as a failure. request must report a failure as such a function, not throw.
//
// An older load does not end before the newest one is committed, so that code that awaits the load (to give the focus
// back after an action, say) looks at the final state and not at the one that this load dropped. Nothing is skipped
// or blocked: every load asks the server, so the reload after an action always runs.
export function latestLoad(request: () => Promise<() => void>): () => Promise<void> {
  let started = 0
  let newest: Promise<void> = Promise.resolve()

  return () => {
    const mine = ++started
    const run = (async () => {
      const commit = await request()
      if (mine === started) {
        commit()

        return
      }

      await newest
    })()
    newest = run

    return run
  }
}
