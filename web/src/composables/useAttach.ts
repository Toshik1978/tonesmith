import { nextTick, ref, watch, type Ref } from 'vue'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import type { components } from '../api/schema'
import { focusAfterAction } from './focusAfterAction'
import { ask, reasonOf } from './pageRequest'
import { useGoneRefusal } from './useGoneRefusal'
import { useSessionEnded } from './useSessionEnded'
import { useToasts } from './useToasts'

// useAttach is what a dialog does that attaches an entry of the Library to a song, with the note that is typed in it. The
// dialog closes when that is done. noteInput is the field of the note, and gone runs when there is no such entry or song
// any more. Each opening starts anew: an answer that arrives after the dialog was closed changes nothing in a later one.
export function useAttach(
  open: Ref<boolean>,
  { noteInput, gone }: { noteInput: () => HTMLElement | null | undefined; gone: () => void },
) {
  const api = useApi()
  const sessionEnded = useSessionEnded()
  const toasts = useToasts()
  const toldElsewhere = useGoneRefusal()

  const note = ref('')
  const noteError = ref('')
  // failure says why nothing was attached, and at what the dialog shows that.
  const failure = ref({ at: '', reason: '' })
  const busy = ref(false)
  let showing = 0

  function forget() {
    noteError.value = ''
    failure.value = { at: '', reason: '' }
  }

  watch(open, (isOpen) => {
    showing++
    if (isOpen) {
      note.value = ''
      busy.value = false
      forget()
    }
  })

  async function attach({
    song,
    entry,
    at,
    failed,
    before = '',
    done,
  }: {
    // song and entry are the IDs of both.
    song: string
    entry: string
    at: string
    // failed says what did not work, for a refusal that has no place any more.
    failed: string
    // before stands before the reason of a refusal.
    before?: string
    done: (song: components['schemas']['Song']) => void
  }) {
    if (busy.value) {
      return
    }

    const mine = showing
    busy.value = true
    forget()
    const answer = await ask(() =>
      api.PUT('/api/v1/songs/{id}/entries/{entry_id}', {
        params: { path: { id: song, entry_id: entry } },
        // Without a note, one that the entry got meanwhile stays.
        body: note.value.trim() ? { note: note.value } : {},
      }),
    )
    const closed = mine !== showing
    if (!closed) {
      busy.value = false
    }

    if (answer.data) {
      if (!closed) {
        open.value = false
      }
      done(answer.data)
    } else if (answer.response?.status === 401) {
      if (!closed) {
        open.value = false
      }
      await sessionEnded()
    } else if (!toldElsewhere(answer, failed, { closed })) {
      if (answer.error?.code === 'not_found') {
        toasts.error(reasonOf(answer))
        open.value = false
        gone()

        return
      }

      noteError.value = fieldErrors(answer.error).note ?? ''
      if (noteError.value) {
        await nextTick()
        noteInput()?.focus()
      } else {
        failure.value = { at, reason: `${before}${reasonOf(answer)}` }
        // The button is there still, unless another search took its result away.
        await focusAfterAction(noteInput)
      }
    }
  }

  return { note, noteError, failure, busy, attach }
}
