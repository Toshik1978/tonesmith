import { ref } from 'vue'

import { focusAfterAction } from './focusAfterAction'

// useRetryLoad runs the load of a page again when the user asks for another try after it failed. Only one try runs at
// a time, so that two quick presses cannot start two loads whose answers overwrite each other (retrying says one is
// running, for the button to show). The button that asked, which the retry event of LoadFailure brings, is not replaced
// and not disabled natively, so that it keeps the keyboard focus while the request runs and when it failed again; it is
// given the focus when a press did not (some browsers do not focus a button that is clicked). When the load worked, or
// the failure became one that no other try can help with, the button is gone: the focus then goes to the first of the
// controls that can take it, usually the heading of the page or section.
export function useRetryLoad(
  load: () => Promise<unknown>,
  ...controls: Array<() => HTMLElement | null | undefined>
) {
  const retrying = ref(false)

  async function retry(button?: HTMLElement) {
    if (retrying.value) {
      return
    }

    retrying.value = true
    try {
      await load()
    } finally {
      retrying.value = false
    }

    await focusAfterAction(() => button, ...controls)
  }

  return { retrying, retry }
}
