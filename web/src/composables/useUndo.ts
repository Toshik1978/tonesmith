import { ref } from 'vue'

import { useApi } from '../api/client'
import { reasonOf } from './pageRequest'
import { useGoneRefusal } from './useGoneRefusal'
import { useLossQuestion } from './useLossQuestion'
import { useSessionEnded } from './useSessionEnded'
import { useToasts } from './useToasts'

// useUndo takes decisions about folders and files back, one at a time. reload has the page load again what it shows,
// also when the decision was gone already. failure says why the last one was refused.
// The page shows LossDialog with asking and goOn, see useLossQuestion.
export function useUndo(reload: () => Promise<void>) {
  const api = useApi()
  const sessionEnded = useSessionEnded()
  const toasts = useToasts()
  const toldElsewhere = useGoneRefusal()
  const { asking, goOn, send } = useLossQuestion()

  const busy = ref(false)
  const failure = ref('')

  async function undo(library_id: string, path: string) {
    if (busy.value) {
      return
    }

    busy.value = true
    failure.value = ''
    const answer = await send((wanted) =>
      api.DELETE('/api/v1/library/placements', {
        params: { query: { library_id, path, ...wanted } },
      }),
    )
    if (!answer) {
      busy.value = false

      return
    }
    if (answer.response?.ok) {
      toasts.success(`The decision about ${path} is taken back.`)
      await reload()
    } else if (answer.response?.status === 401) {
      await sessionEnded()
    } else if (!toldElsewhere(answer, `Taking back the decision about ${path} failed.`)) {
      if (answer.error?.code === 'not_found') {
        toasts.error(reasonOf(answer))
        await reload()
      } else {
        failure.value = reasonOf(answer)
      }
    }
    busy.value = false
  }

  return { busy, failure, undo, asking, goOn }
}
