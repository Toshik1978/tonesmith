<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useAttach } from '../../composables/useAttach'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { useTyping } from '../../composables/useTyping'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'
import NewSong from './NewSong.vue'
import NoteField from './NoteField.vue'

type SongName = components['schemas']['SongName']

// AddToSong is the dialog that attaches an entry of the Library to a song of the user, which is there or new, with a note
// if there is one. A press on "Add" does it.
const { entry } = defineProps<{
  entry: { id: string; title: string }
  // has are the IDs of the songs that have the entry. They are marked.
  has: string[]
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved says that a song has the entry with this ID now.
  saved: [entry: string]
  // gone says that there is no such entry or song any more.
  gone: []
}>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()

const id = useId()
const field = ref<HTMLInputElement | null>(null)
const noteField = ref<InstanceType<typeof NoteField> | null>(null)
const words = ref('')
const adding = ref(false)

// Found is what the server found, with the words it was asked for; searchError is why it did not answer them.
const found = shallowRef<{ q: string; songs: SongName[]; more: boolean } | null>(null)
const searchError = ref('')

const load = latestLoad(async () => {
  const q = words.value.trim()
  const answer = await ask(() =>
    api.GET('/api/v1/songs', { params: { query: { q: q || undefined } } }),
  )
  if (answer.response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    const { data } = answer
    searchError.value = data ? '' : (fieldErrors(answer.error).q ?? reasonOf(answer))
    found.value = data ? { q, songs: data.songs, more: data.next_cursor !== null } : null
  }
})

const { typed, searchNow } = useTyping(load)

const { note, noteError, failure, busy, attach } = useAttach(open, {
  noteInput: () => noteField.value?.input,
  gone: () => emit('gone'),
})

watch(open, async (isOpen) => {
  adding.value = false
  if (!isOpen) {
    return
  }

  words.value = ''
  found.value = null
  searchError.value = ''
  void searchNow()
  // The dialog opens with the next update, and only then the search can take the focus.
  await nextTick()
  field.value?.focus()
})

const status = computed(() => {
  if (!found.value) {
    return searchError.value ? '' : 'Loading your songs…'
  }

  const { q, songs, more } = found.value
  if (more) {
    return 'Only the first songs are listed. Search for the title to find another.'
  }
  if (songs.length === 0) {
    return q ? `No song found for “${q}”.` : 'You have no songs yet.'
  }

  const counted = songs.length === 1 ? '1 song' : `${songs.length} songs`

  return q ? `${counted} for “${q}”` : counted
})

// Two songs can have one title.
const nameOf = ({ title, artist }: SongName) => [title, artist].filter(Boolean).join(', ')

function choose(song: SongName, isNew = false) {
  const { id: chosen, title } = entry

  return attach({
    song: song.id,
    entry: chosen,
    at: isNew ? 'new' : song.id,
    failed: `Adding ${title} to ${song.title} failed.`,
    before: isNew ? `${song.title} is there, but this was not added to it. ` : '',
    done() {
      toasts.success(`${title} is added to ${song.title}.`)
      emit('saved', chosen)
    },
  })
}
</script>

<template>
  <DetailDialog v-model:open="open" title="Add to a song">
    <div class="flex max-w-2xl flex-col gap-4">
      <p class="font-semibold wrap-anywhere">{{ entry.title }}</p>
      <div class="flex flex-col gap-1">
        <label :for="`${id}-words`" class="font-semibold">Search your songs</label>
        <input
          :id="`${id}-words`"
          ref="field"
          v-model="words"
          type="search"
          autocomplete="off"
          :class="inputClass"
          :aria-invalid="searchError ? 'true' : undefined"
          :aria-describedby="searchError ? `${id}-error` : undefined"
          @input="typed"
          @keydown.enter.prevent="searchNow"
        />
        <p v-if="searchError" :id="`${id}-error`" class="text-destructive">{{ searchError }}</p>
      </div>
      <NoteField
        ref="noteField"
        v-model="note"
        hint="Stands at this entry on the page of the song, such as “page 42”."
        :error="noteError"
        :busy="busy"
      />
      <div class="flex flex-col items-start gap-2">
        <p
          v-if="failure.at === 'new'"
          role="alert"
          :class="alertVariants({ variant: 'destructive' })"
        >
          {{ failure.reason }}
        </p>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="adding = true"
        >
          New song
        </button>
      </div>
      <div class="flex flex-col gap-2">
        <p role="status" class="text-sm wrap-anywhere text-muted-foreground">{{ status }}</p>
        <ul v-if="found?.songs.length" role="list" data-songs class="border-t border-border">
          <li
            v-for="song in found.songs"
            :key="song.id"
            class="flex flex-wrap items-center gap-2 border-b border-border py-2"
          >
            <div class="flex min-w-0 flex-1 basis-40 flex-col">
              <p data-title class="font-semibold wrap-anywhere">{{ song.title }}</p>
              <p v-if="song.artist" class="text-sm wrap-anywhere">{{ song.artist }}</p>
              <p v-else class="text-sm text-muted-foreground">No artist</p>
            </div>
            <p v-if="has.includes(song.id)" class="text-sm text-muted-foreground">Has it already</p>
            <button
              v-else
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Add to ${nameOf(song)}`"
              @click="choose(song)"
            >
              Add
            </button>
            <p
              v-if="failure.at === song.id"
              role="alert"
              :class="[alertVariants({ variant: 'destructive' }), 'basis-full']"
            >
              {{ failure.reason }}
            </p>
          </li>
        </ul>
      </div>
    </div>
  </DetailDialog>
  <!-- Beside the dialog, so that Escape and the backdrop close this one only. -->
  <NewSong v-model:open="adding" :words="words.trim()" stays @added="choose($event, true)" />
</template>
