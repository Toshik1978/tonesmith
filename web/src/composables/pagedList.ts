import { ref, shallowRef } from 'vue'

import { latestLoad } from './latestLoad'
import { useShowMore } from './useShowMore'

interface Page<T> {
  items: T[]
  cursor: string
  commit?: () => void
}

// pagedList is a list that the server gives page by page, with "Show more" (docs/DESIGN.md, "A search and its results").
// fetchPage asks for the page at a cursor, without one for the first, and answers null when that failed; an empty cursor
// says that there is no other. What else the page needs of an answer is written in its commit, which runs only when the
// answer is taken: one that a newer load overtook changes nothing. failed are the sentences for a failure.
//
// load loads the list again after a change, as many items as it shows, so that the user stays where they are. items is
// null until something was loaded, and stays when a later load fails.
export function pagedList<T>(
  fetchPage: (cursor?: string) => Promise<Page<T> | null>,
  failed: { load: string; more: string },
) {
  const items = shallowRef<T[] | null>(null)
  const cursor = ref('')
  const loadError = ref('')

  const { loadingMore, moreError, showMore } = useShowMore({
    async next() {
      const page = await fetchPage(cursor.value)

      return (
        page &&
        (() => {
          page.commit?.()
          items.value = [...items.value!, ...page.items]
          cursor.value = page.cursor
        })
      )
    },
    loaded: () => items.value,
    count: () => items.value?.length ?? 0,
    failed: failed.more,
  })

  const load = latestLoad(async () => {
    const shown = items.value?.length ?? 0
    const loaded: T[] = []
    let next: string | undefined
    let commit: Page<T>['commit']
    do {
      const page = await fetchPage(next)
      if (!page) {
        return () => {
          loadError.value = failed.load
        }
      }
      loaded.push(...page.items)
      next = page.cursor
      commit = page.commit
    } while (next && loaded.length < shown)

    return () => {
      commit?.()
      items.value = loaded
      cursor.value = next ?? ''
      loadError.value = ''
      moreError.value = ''
    }
  })

  // clear takes away what is shown, before the list of something else is loaded.
  function clear() {
    items.value = null
    cursor.value = ''
    loadError.value = ''
    moreError.value = ''
  }

  return { items, cursor, loadError, loadingMore, moreError, load, showMore, clear }
}
