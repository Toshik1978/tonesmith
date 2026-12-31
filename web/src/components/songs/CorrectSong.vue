<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { useOpenSong } from '../../composables/openSong'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'

type Song = components['schemas']['Song']

// CorrectSong is the dialog that corrects the title and the artist of a song. When another song has these names, it leads
// to that one.
const { song } = defineProps<{
  // song is null while its page has none, and the dialog is closed then.
  song: Song | null
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved brings the song as it is with the change.
  saved: [song: Song]
  // gone says that there is no such song any more.
  gone: []
}>()

const api = useApi()
const openSong = useOpenSong()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const title = ref('')
const artist = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
// taken is the other song that has these names.
const taken = ref('')
const busy = ref(false)

const form = ref<HTMLFormElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)
const artistInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
  title: `${id}-title`,
  titleError: `${id}-title-error`,
  artist: `${id}-artist`,
  artistError: `${id}-artist-error`,
}

function forget() {
  errors.value = {}
  failure.value = ''
  taken.value = ''
}

watch(open, async (isOpen) => {
  if (!isOpen) {
    return
  }

  title.value = song?.title ?? ''
  artist.value = song?.artist ?? ''
  forget()
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  titleInput.value?.focus()
})

async function save() {
  if (busy.value || !song) {
    return
  }

  busy.value = true
  forget()
  const path = { id: song.id }
  const answer = await ask(() =>
    api.PATCH('/api/v1/songs/{id}', {
      params: { path },
      body: { title: title.value, artist: artist.value },
    }),
  )
  busy.value = false

  if (answer.data) {
    toasts.success('The song is corrected.')
    open.value = false
    emit('saved', answer.data)
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Correcting the song failed.', { closed: !open.value })) {
    if (answer.error?.code === 'not_found') {
      toasts.error(reasonOf(answer))
      open.value = false
      emit('gone')

      return
    }

    errors.value = fieldErrors(answer.error)
    if (errors.value.title || errors.value.artist) {
      await focusRefused(
        () => form.value,
        () => (errors.value.title ? titleInput.value : artistInput.value),
      )
    } else {
      failure.value = reasonOf(answer)
      taken.value = answer.error?.song_id ?? ''
      await focusAfterAction(() => button.value)
    }
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" title="Correct title and artist">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <div v-if="failure" :class="alertVariants({ variant: 'destructive' })">
        <p role="alert">{{ failure }}</p>
        <!-- A plain press leads there as an action does, so that the title of that song gets the focus. -->
        <RouterLink
          v-if="taken"
          v-slot="{ href }"
          custom
          :to="{ name: 'song', params: { id: taken } }"
          ><a
            :href="href"
            class="inline-flex min-h-11 items-center underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            @click.exact.prevent="openSong(taken)"
            >Go to that song</a
          ></RouterLink
        >
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.title" class="font-semibold"
          >Title<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.title"
          ref="titleInput"
          v-model="title"
          name="title"
          type="text"
          autocomplete="off"
          required
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.title ? 'true' : undefined"
          :aria-describedby="errors.title ? ids.titleError : undefined"
        />
        <p v-if="errors.title" :id="ids.titleError" class="text-destructive">{{ errors.title }}</p>
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.artist" class="font-semibold">Artist</label>
        <input
          :id="ids.artist"
          ref="artistInput"
          v-model="artist"
          name="artist"
          type="text"
          autocomplete="off"
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.artist ? 'true' : undefined"
          :aria-describedby="errors.artist ? ids.artistError : undefined"
        />
        <p v-if="errors.artist" :id="ids.artistError" class="text-destructive">
          {{ errors.artist }}
        </p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          Save song
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
