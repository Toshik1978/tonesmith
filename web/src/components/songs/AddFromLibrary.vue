<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'

import type { components } from '../../api/schema'
import { useAttach } from '../../composables/useAttach'
import { useToasts } from '../../composables/useToasts'
import DetailDialog from '../DetailDialog.vue'
import EntryPicker from '../library/EntryPicker.vue'
import { alertVariants } from '../ui/alert'
import NoteField from './NoteField.vue'

// AddFromLibrary is the dialog that attaches an entry of the Library to a song, with a note if there is one. A press on
// "Add" does it.
const { song } = defineProps<{
  // song is the ID of the song.
  song: string
  // has are the IDs of the entries that it has.
  has: string[]
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved brings the song as it is with the entry.
  saved: [song: components['schemas']['Song']]
  // gone says that there is no such entry or song any more.
  gone: []
}>()

const toasts = useToasts()

const picker = ref<InstanceType<typeof EntryPicker> | null>(null)
const noteField = ref<InstanceType<typeof NoteField> | null>(null)

const { note, noteError, failure, busy, attach } = useAttach(open, {
  noteInput: () => noteField.value?.input,
  gone: () => emit('gone'),
})

watch(open, async (isOpen) => {
  if (isOpen) {
    // The dialog opens with the next update, and only then the search can take the focus.
    await nextTick()
    picker.value?.focus()
  }
})

const choose = (entry: { id: string; title: string }) =>
  attach({
    song,
    entry: entry.id,
    at: entry.id,
    failed: `Adding ${entry.title} failed.`,
    done(changed) {
      toasts.success(`${entry.title} is added to the song.`)
      emit('saved', changed)
    },
  })
</script>

<template>
  <DetailDialog v-model:open="open" title="Add from the Library">
    <EntryPicker ref="picker" class="max-w-2xl" :has="has" :busy="busy" @choose="choose">
      <template #fields>
        <NoteField
          ref="noteField"
          v-model="note"
          class="py-2"
          hint="Goes with what you add, such as “page 42”."
          :error="noteError"
          :busy="busy"
        />
      </template>
      <template #refusal="{ entry }">
        <p
          v-if="failure.at === entry"
          role="alert"
          :class="[alertVariants({ variant: 'destructive' }), 'basis-full']"
        >
          {{ failure.reason }}
        </p>
      </template>
    </EntryPicker>
  </DetailDialog>
</template>
