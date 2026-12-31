<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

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

// NewSong is the dialog that adds a song by its title and leads to its page, or to that of the song that has this name
// already.
const { words, stays = false } = defineProps<{
  // words are those of the search, which the title starts with.
  words: string
  // stays has the owner go on with the song in place of its page (added).
  stays?: boolean
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ added: [song: components['schemas']['Song']] }>()

const api = useApi()
const openSong = useOpenSong()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const title = ref('')
const artist = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)

// form is there while the dialog is open and its page was not left.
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

watch(open, async (isOpen) => {
  if (!isOpen) {
    return
  }

  title.value = words
  artist.value = ''
  errors.value = {}
  failure.value = ''
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  titleInput.value?.focus()
})

// goOn leads to the song, which is new or was there already, or tells of it when the dialog was closed meanwhile.
async function goOn(song: components['schemas']['Song'], isNew: boolean) {
  const closed = !form.value
  if (stays && !closed) {
    open.value = false
    emit('added', song)

    return
  }

  const link = closed
    ? { label: 'Go to the song', to: { name: 'song', params: { id: song.id } } }
    : undefined
  if (isNew) {
    toasts.success('The song is added.', { link })
  } else {
    toasts.info('You already have this song.', { link })
  }
  if (!closed) {
    open.value = false
    await openSong(song.id)
  }
}

async function save() {
  if (busy.value) {
    return
  }

  busy.value = true
  errors.value = {}
  failure.value = ''
  const answer = await ask(() =>
    api.POST('/api/v1/songs', { body: { title: title.value, artist: artist.value } }),
  )
  busy.value = false

  if (answer.data) {
    await goOn(answer.data, answer.response?.status === 201)
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Adding the song failed.', { closed: !open.value })) {
    errors.value = fieldErrors(answer.error)
    if (errors.value.title || errors.value.artist) {
      await focusRefused(
        () => form.value,
        () => (errors.value.title ? titleInput.value : artistInput.value),
      )
    } else {
      failure.value = reasonOf(answer)
      await focusAfterAction(() => button.value)
    }
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" title="New song">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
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
          Add song
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
