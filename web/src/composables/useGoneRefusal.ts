import { onBeforeUnmount } from 'vue'

import { fieldErrors } from '../api/problems'
import { reasonOf, type PageAnswer } from './pageRequest'
import { useToasts } from './useToasts'

// useGoneRefusal returns what a form or an action does with a refusal before it shows it in its place. By the time of
// the answer that place may be gone, because the user left the page, or because closed says so, as for a dialog that
// was closed. Silence would read as success, so the refusal is then a toast that starts with failed, the words for what
// did not work, and the function answers true: there is nothing left to show it in.
export function useGoneRefusal() {
  const toasts = useToasts()
  let left = false
  onBeforeUnmount(() => {
    left = true
  })

  return function toldElsewhere(
    answer: PageAnswer<unknown>,
    failed: string,
    { closed = false, tooMany }: { closed?: boolean; tooMany?: string } = {},
  ): boolean {
    if (!left && !closed) {
      return false
    }

    // The message of a field says more than the detail of the refusal that names it.
    const reason = Object.values(fieldErrors(answer.error))[0] ?? reasonOf(answer, tooMany)
    toasts.error(`${failed} ${reason}`)

    return true
  }
}
