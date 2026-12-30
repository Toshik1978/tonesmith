import { ref, shallowRef } from 'vue'

import { focusAfterAction } from './focusAfterAction'
import { latestLoad } from './latestLoad'

type Focus = () => HTMLElement | null | undefined

// pagedList is a list that the server gives page by page, with "Show more" (docs/DESIGN.md, "A search and its results").
// fetchPage asks for the page at a cursor, without one for the first, and answers null when that failed; an empty cursor
// says that there is no other. failed are the sentences for that.
//
// load loads the list again after a change, as many items as it shows, so that the user stays where they are. items is
// null until something was loaded, and stays when a later load fails.
export function pagedList<T>(
  fetchPage: (cursor?: string) => Promise<{ items: T[]; cursor: string } | null>,
  failed: { load: string; more: string },
) {
  const items = shallowRef<T[] | null>(null)
  const cursor = ref('')
  const loadError = ref('')
  const loadingMore = ref(false)
  const moreError = ref('')

  const load = latestLoad(async () => {
    const shown = items.value?.length ?? 0
    const loaded: T[] = []
    let next: string | undefined
    do {
      const page = await fetchPage(next)
      if (!page) {
        return () => {
          loadError.value = failed.load
        }
      }
      loaded.push(...page.items)
      next = page.cursor
    } while (next && loaded.length < shown)

    return () => {
      items.value = loaded
      cursor.value = next ?? ''
      loadError.value = ''
      moreError.value = ''
    }
  })

  // showMore adds the next page, unless the list was loaded again meanwhile. The button goes with the last items; the
  // focus then goes to the first of the new ones in list, where to read on.
  async function showMore(button: Focus, list: Focus, heading: Focus) {
    const before = items.value
    if (loadingMore.value || !before) {
      return
    }

    loadingMore.value = true
    moreError.value = ''
    const page = await fetchPage(cursor.value)
    loadingMore.value = false
    if (items.value !== before) {
      return
    }

    if (page) {
      items.value = [...before, ...page.items]
      cursor.value = page.cursor
    } else {
      moreError.value = failed.more
    }
    await focusAfterAction(
      button,
      () => list()?.children[before.length] as HTMLElement | undefined,
      heading,
    )
  }

  return { items, cursor, loadError, loadingMore, moreError, load, showMore }
}
