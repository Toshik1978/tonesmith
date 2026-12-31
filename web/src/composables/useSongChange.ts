import { ref, watch } from 'vue'

import { focusAfterAction } from './focusAfterAction'
import { ask, reasonOf, type PageAnswer } from './pageRequest'
import { useGoneRefusal } from './useGoneRefusal'
import { useSessionEnded } from './useSessionEnded'
import { useToasts } from './useToasts'

// useSongChange sends what is changed without a form on a page that shows id, such as a song, one change at a time. reload
// is for what is no more. failure says why the last one was refused, and at what the page shows that. An answer that
// comes after the page went to another id is only told.
export function useSongChange(id: () => string, reload: () => Promise<void>) {
  const sessionEnded = useSessionEnded()
  const toasts = useToasts()
  const toldElsewhere = useGoneRefusal()

  const busy = ref(false)
  const failure = ref({ at: '', reason: '' })

  function forget() {
    busy.value = false
    failure.value = { at: '', reason: '' }
  }
  watch(id, forget)

  async function change<T>({
    at,
    failed,
    button,
    reason = reasonOf,
    request,
    done,
  }: {
    at: string
    // failed says what did not work, for a refusal that has no place any more. A function is asked after the answer.
    failed: string | (() => string)
    // button is what asked, which gets the focus back after a refusal.
    button: () => HTMLElement | null
    // reason puts a refusal into words.
    reason?: (answer: PageAnswer<unknown>) => string
    request: () => Promise<PageAnswer<T>>
    // done takes the answer. It minds itself whether the page still shows the same.
    done: (data: T) => Promise<void>
  }) {
    if (busy.value) {
      return
    }

    const asked = id()
    forget()
    busy.value = true
    const answer = await ask(request)
    const left = asked !== id()
    if (!left) {
      busy.value = false
    }

    if (answer.response?.ok) {
      await done(answer.data as T)
    } else if (answer.response?.status === 401) {
      await sessionEnded()
    } else if (
      !toldElsewhere(answer, typeof failed === 'string' ? failed : failed(), { closed: left })
    ) {
      if (answer.error?.code === 'not_found') {
        toasts.error(reasonOf(answer))
        await reload()
      } else {
        failure.value = { at, reason: reason(answer) }
        await focusAfterAction(button)
      }
    }
  }

  return { busy, failure, change }
}
