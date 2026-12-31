import { onBeforeUnmount, ref, watch } from 'vue'

const pause = 300

// useSearchWords is the field of a search whose words are in the address of the page (docs/DESIGN.md, "A search and its
// results"). asked gives the words of the address. search changes the address to the words in the field, which take
// returns; it runs when the typing has stopped, and at once with submit. Where the address has these words already,
// submit runs again in its place, as after a failure. The page itself loads when its address changes.
export function useSearchWords(
  asked: () => string,
  { search, again }: { search: () => unknown; again: () => unknown },
) {
  // words is what stands in the field, which is ahead of the address until the typing stops.
  const words = ref(asked())
  // The words that the page itself has put into the address. They do not replace what is typed.
  let sent = asked()
  let timer: ReturnType<typeof setTimeout> | undefined

  onBeforeUnmount(() => clearTimeout(timer))

  watch(asked, (now) => {
    if (now !== sent) {
      clearTimeout(timer)
      words.value = now
      sent = now
    }
  })

  // take returns the words for an address that the page goes to.
  function take() {
    clearTimeout(timer)
    sent = words.value.trim()

    return sent
  }

  function typed() {
    clearTimeout(timer)
    timer = setTimeout(search, pause)
  }

  const submit = () => (words.value.trim() === asked() ? again() : search())

  return { words, take, typed, submit }
}
