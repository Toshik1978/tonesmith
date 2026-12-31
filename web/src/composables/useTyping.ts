import { onBeforeUnmount } from 'vue'

// useTyping runs the search of a dialog as the user types in its field: with typed once the typing has stopped, and with
// searchNow at once. A page keeps its words in the address instead (useSearchWords).
export function useTyping(search: () => Promise<void>) {
  let timer: ReturnType<typeof setTimeout> | undefined
  onBeforeUnmount(() => clearTimeout(timer))

  function typed() {
    clearTimeout(timer)
    timer = setTimeout(search, 300)
  }

  function searchNow() {
    clearTimeout(timer)

    return search()
  }

  return { typed, searchNow }
}
