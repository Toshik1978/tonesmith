import { onBeforeUnmount, ref, watch } from 'vue'

import { ask, type PageAnswer } from './pageRequest'

// Wanted is what a decision about a folder or file says when it may delete an entry with corrections.
type Wanted = { lose_corrections?: true }

// useLossQuestion sends decisions about folders and files, and asks the user before one deletes an entry on which they
// corrected something: only the server knows that, and refuses it once. The component shows LossDialog, with asking for
// whether it is open and goOn for its consent.
export function useLossQuestion() {
  const asking = ref(false)
  let answered: (goOn: boolean) => void = () => {}
  let left = false
  onBeforeUnmount(() => {
    left = true
  })

  const goOn = () => answered(true)
  // Whatever closes the dialog without that consent is a no.
  watch(asking, (isOpen) => {
    if (!isOpen) {
      answered(false)
    }
  })

  // send returns the answer to request, or null when the user did not want it. Nobody is asked where the place to ask
  // is gone, because the user left the page or because closed says so: the refusal is the answer then.
  async function send<T>(
    request: (wanted: Wanted) => Promise<PageAnswer<T>>,
    closed: () => boolean = () => false,
  ): Promise<PageAnswer<T> | null> {
    const answer = await ask(() => request({}))
    if (answer.error?.code !== 'corrections_lost' || left || closed()) {
      return answer
    }

    asking.value = true
    const wanted = await new Promise<boolean>((resolve) => {
      answered = resolve
    })

    return wanted ? ask(() => request({ lose_corrections: true })) : null
  }

  return { asking, goOn, send }
}
