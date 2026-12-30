import { inject, readonly, ref, type InjectionKey } from 'vue'

import type { ApiClient } from '../api/client'
import { ask } from './pageRequest'

// createUnsorted keeps how many folders and files wait to be sorted, for the navigation. It asks when it is told to:
// after a user signed in and after a decision. A page that has the number from the server anyway sets it.
export function createUnsorted() {
  const total = ref(0)
  let latest = 0

  // set takes a number that is known. An answer that was asked for before is older, and dropped.
  function set(known: number) {
    latest++
    total.value = known
  }

  // refresh asks the server. A failure is not told: the number is a courtesy, and the one before stays.
  async function refresh(api: ApiClient) {
    const mine = ++latest
    const { data } = await ask(() =>
      api.GET('/api/v1/library/unsorted', { params: { query: { limit: 1 } } }),
    )
    if (data && mine === latest) {
      total.value = data.total
    }
  }

  return { total: readonly(total), set, refresh }
}

export type Unsorted = ReturnType<typeof createUnsorted>

// appUnsorted is the number of the running application.
export const appUnsorted = createUnsorted()

export const unsortedKey: InjectionKey<Unsorted> = Symbol('unsorted')

export function useUnsorted(): Unsorted {
  return inject(unsortedKey, appUnsorted)
}
