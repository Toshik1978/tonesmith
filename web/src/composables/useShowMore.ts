import { ref } from 'vue'

import { focusAfterAction } from './focusAfterAction'

type Focus = () => HTMLElement | null | undefined

// useShowMore is the button "Show more" below a list that the server gives page by page (docs/DESIGN.md, "A search and
// its results").
//
// next asks for the next page and returns what adds it to the list, or null when that failed; failed is the sentence for
// it. loaded changes when the list is loaded anew: a page that comes after that is dropped. count is how many items are
// listed.
export function useShowMore(list: {
  next: () => Promise<(() => void) | null>
  loaded: () => unknown
  count: () => number
  failed: string
}) {
  const loadingMore = ref(false)
  const moreError = ref('')

  // showMore adds the next page. The button goes with the last items; the focus then goes to the first of the new ones
  // in rows, where to read on.
  async function showMore(button: Focus, rows: Focus, heading: Focus) {
    const before = list.loaded()
    if (loadingMore.value || !before) {
      return
    }

    const count = list.count()
    loadingMore.value = true
    moreError.value = ''
    const add = await list.next()
    loadingMore.value = false
    if (list.loaded() !== before) {
      return
    }

    if (add) {
      add()
    } else {
      moreError.value = list.failed
    }
    await focusAfterAction(
      button,
      () => rows()?.children[count] as HTMLElement | undefined,
      heading,
    )
  }

  return { loadingMore, moreError, showMore }
}
