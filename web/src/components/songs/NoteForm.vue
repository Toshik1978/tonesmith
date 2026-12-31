<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { nameOfEntry } from './entries'
import NoteField from './NoteField.vue'

// NoteForm is the dialog with the note of an entry that a song has. An empty one takes the note away.
const { song, entry = undefined } = defineProps<{
  // song is the ID of the song.
  song: string
  // entry is there once the dialog was opened.
  entry?: components['schemas']['SongEntry']
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved brings the song as it is with the change.
  saved: [song: components['schemas']['Song']]
  // gone says that there is no such entry or song any more.
  gone: []
}>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const note = ref('')
const noteError = ref('')
const failure = ref('')
const busy = ref(false)
const name = computed(() => (entry ? nameOfEntry(entry) : ''))

const form = ref<HTMLFormElement | null>(null)
const field = ref<InstanceType<typeof NoteField> | null>(null)
const button = ref<HTMLButtonElement | null>(null)

watch(open, async (isOpen) => {
  if (!isOpen) {
    return
  }

  note.value = entry?.note ?? ''
  noteError.value = ''
  failure.value = ''
  // The dialog opens with the next update, and only then its field can take the focus.
  await nextTick()
  field.value?.input?.focus()
})

async function save() {
  if (busy.value || !entry) {
    return
  }

  busy.value = true
  noteError.value = ''
  failure.value = ''
  const path = { id: song, entry_id: entry.entry_id! }
  const body = { note: note.value }
  const answer = await ask(() =>
    api.PUT('/api/v1/songs/{id}/entries/{entry_id}', { params: { path }, body }),
  )
  busy.value = false

  if (answer.data) {
    toasts.success(body.note.trim() ? 'The note is saved.' : 'The note is taken away.')
    open.value = false
    emit('saved', answer.data)
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Saving the note failed.', { closed: !open.value })) {
    if (answer.error?.code === 'not_found') {
      toasts.error(reasonOf(answer))
      open.value = false
      emit('gone')

      return
    }

    noteError.value = fieldErrors(answer.error).note ?? ''
    if (noteError.value) {
      await focusRefused(
        () => form.value,
        () => field.value?.input ?? null,
      )
    } else {
      failure.value = reasonOf(answer)
      await focusAfterAction(() => button.value)
    }
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" :title="entry?.note ? 'Change note' : 'Add a note'">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <p class="font-semibold wrap-anywhere">{{ name }}</p>
      <NoteField
        ref="field"
        v-model="note"
        hint="Such as “page 42”. An empty field takes the note away."
        :error="noteError"
        :busy="busy"
      />
      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          Save note
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
