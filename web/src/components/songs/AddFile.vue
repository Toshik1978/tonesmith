<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fileUpload, type FileAnswer, type SendingState } from '../../api/fileUpload'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { asUpload } from '../../api/upload'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { useOpenSong } from '../../composables/openSong'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { fileInputClass, inputClass, selectClass } from '../ui/field'
import { saysNames, titleOf, wrongWith } from './files'

// AddFile is the dialog that adds a file to a song. Without a song it asks for title and artist, which it proposes from
// the file, makes that song when there is none, and leads to its page. Closing the dialog ends the sending. How the file
// goes to the server is the matter of api/fileUpload.ts.
const { libraries, song = undefined } = defineProps<{
  // libraries are those to which the user may add files, at least one while the dialog is open.
  libraries: components['schemas']['LibraryName'][]
  // song is the ID of the song.
  song?: string
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved brings the song as it is with the file.
  saved: [song: components['schemas']['Song']]
  // stale says that the page may show no longer what there is.
  stale: []
}>()

const api = useApi()
const openSong = useOpenSong()
const sessionEnded = useSessionEnded()
const toasts = useToasts()

const file = shallowRef<File>()
const library = ref('')
const title = ref('')
const artist = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
// What the server says of a file that is in the folder although adding it failed. It is not to be sent again.
const kept = ref('')
// The song that was made for the file, or found.
const made = ref('')
const reading = ref(false)
const sending = ref(false)
// How much of the file has gone out, from 0 to 1.
const sent = ref(0)
const state = ref<SendingState>('sending')
const stopped = ref('')

const form = ref<HTMLFormElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)
const artistInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const keptButton = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
  file: `${id}-file`,
  fileHint: `${id}-file-hint`,
  fileError: `${id}-file-error`,
  library: `${id}-library`,
  title: `${id}-title`,
  titleError: `${id}-title-error`,
  artist: `${id}-artist`,
  artistHint: `${id}-artist-hint`,
  artistError: `${id}-artist-error`,
}

// Each reading and each sending has a controller of its own, which is aborted when the user goes on without it. What
// is answered after that, also in a later showing of the dialog, changes nothing.
let readingNow = new AbortController()
let sendingNow = new AbortController()

function stopReading() {
  readingNow.abort()
  reading.value = false
}

// What is on its way, or can go on after a lost connection, and where to.
let upload: (ReturnType<typeof fileUpload> & { of: [string, string, File] }) | undefined

// uploadOf returns the upload that is there when it is the same file to the same place, and else a new one.
function uploadOf(...of: [string, string, File]) {
  if (!upload || upload.of.some((one, index) => one !== of[index])) {
    void upload?.stop()
    upload = { ...fileUpload(api, { song: of[0], library: of[1] }, of[2]), of }
  }

  return upload
}

// stopUpload ends what was sent, and says what became of the file.
async function stopUpload(): Promise<string> {
  sendingNow.abort()
  sending.value = false
  const ended = upload
  upload = undefined
  const mayBeAdded = (await ended?.stop()) ?? false
  if (made.value || mayBeAdded) {
    emit('stale')
  }

  return mayBeAdded
    ? 'Sending was stopped. The file may have been added all the same: look at the song before you add it again.'
    : 'Sending was stopped. The file was not added.'
}

const stopping = 'Stopping…'

async function stopSending() {
  stopped.value = stopping
  const outcome = await stopUpload()
  // The user may have gone on meanwhile.
  if (stopped.value === stopping) {
    stopped.value = outcome
  }
}

// leave ends what runs when the dialog closes or its page goes. What waits to go on is ended, too, but the user knows
// already that it was not sent.
async function leave() {
  stopReading()
  if (sending.value) {
    toasts.info(await stopUpload())
  } else if (upload) {
    await stopUpload()
  }
}

onBeforeUnmount(leave)

function clearOutcome() {
  errors.value = {}
  failure.value = ''
  stopped.value = ''
}

watch(open, async (isOpen) => {
  if (!isOpen) {
    void leave()

    return
  }

  file.value = undefined
  library.value = libraries[0]?.id ?? ''
  title.value = ''
  artist.value = ''
  proposed = { title: '', artist: '' }
  kept.value = ''
  made.value = ''
  sent.value = 0
  clearOutcome()
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  fileInput.value?.focus()
})

let proposed = { title: '', artist: '' }

// propose fills in what the user has not changed.
function propose(next: typeof proposed) {
  if (title.value === proposed.title) {
    title.value = next.title
  }
  if (artist.value === proposed.artist) {
    artist.value = next.artist
  }
  proposed = next
}

async function pick(event: Event) {
  const picked = (event.target as HTMLInputElement).files?.[0]
  stopReading()
  clearOutcome()
  file.value = picked
  errors.value = picked ? { file: wrongWith(picked) } : {}
  if (song || !picked || errors.value.file) {
    return
  }

  const byName = titleOf(picked.name)
  propose({ title: byName, artist: '' })
  if (!saysNames(picked)) {
    return
  }

  const { signal } = (readingNow = new AbortController())
  reading.value = true
  // Without an answer the name of the file stays the proposal.
  const { data } = await ask(() =>
    api.POST('/api/v1/songs/file-facts', {
      params: { query: { name: picked.name } },
      ...asUpload(picked, { signal }),
    }),
  )
  if (signal.aborted) {
    return
  }
  reading.value = false
  if (data) {
    propose({ title: data.title || byName, artist: data.artist })
  }
}

// The fields for title and artist come with the file.
const asksNames = computed(() => !song && file.value !== undefined && !errors.value.file)

// missing says what the user has to do before anything is sent.
function missing(): Record<string, string> {
  if (!file.value) {
    return { file: 'Choose a file.' }
  }
  const wrong = wrongWith(file.value)
  if (wrong) {
    return { file: wrong }
  }

  return song
    ? {}
    : {
        ...(title.value.trim() ? {} : { title: 'Enter the title of the song.' }),
        ...(artist.value.trim() ? {} : { artist: 'Enter the artist of the song.' }),
      }
}

const focusError = () =>
  focusRefused(
    () => form.value,
    () => {
      if (errors.value.file) {
        return fileInput.value
      }

      return errors.value.title ? titleInput.value : artistInput.value
    },
  )

async function save() {
  if (sending.value) {
    return
  }

  clearOutcome()
  errors.value = missing()
  if (Object.keys(errors.value).length > 0) {
    await focusError()

    return
  }

  stopReading()
  const { signal } = (sendingNow = new AbortController())
  const added = file.value!
  state.value = 'sending'
  sending.value = true

  let to = song
  if (!to) {
    const answer = await ask(() =>
      api.POST('/api/v1/songs', { body: { title: title.value, artist: artist.value } }),
    )
    if (signal.aborted) {
      if (answer.data) {
        emit('stale')
      }

      return
    }
    if (!answer.data) {
      await refuse(answer)

      return
    }
    to = made.value = answer.data.id
  }

  const answer = await uploadOf(to, library.value, added).send({
    signal,
    onProgress: (share) => (sent.value = share),
    onState: (now) => (state.value = now),
  })
  if (signal.aborted) {
    return
  }
  if (!answer.data) {
    await refuse(answer, true)

    return
  }

  sending.value = false
  upload = undefined
  toasts.success('The file is added.')
  open.value = false
  if (song) {
    emit('saved', answer.data)
  } else {
    await openSong(to)
  }
}

type Refusal = Omit<FileAnswer, 'data'>

// refuse shows why the song was not made or, with ofFile, why the file was not added.
async function refuse(answer: Refusal, ofFile = false) {
  sending.value = false
  const { error, response } = answer
  if (response?.status === 401) {
    open.value = false
    await sessionEnded()

    return
  }

  if (ofFile && error?.code === 'not_found' && !answer.outcome) {
    toasts.error(
      'The file was not added: the song was deleted, or its library takes no files any more. The page shows what there is now.',
    )
    open.value = false
    emit('stale')

    return
  }

  // Such a failure of the server has a detail only when the file is in the folder all the same.
  if (ofFile && response?.status === 500 && error?.code === 'internal_error' && error.detail) {
    kept.value = error.detail
    await focusAfterAction(() => keptButton.value)
    emit('stale')

    return
  }

  errors.value = fieldErrors(error)
  if (errors.value.title || errors.value.artist) {
    await focusError()

    return
  }

  failure.value = whyNot(answer, ofFile)
  if (made.value || answer.outcome) {
    emit('stale')
  }
  await focusAfterAction(() => button.value)
}

function whyNot(answer: Refusal, ofFile: boolean): string {
  // It can come from a proxy, whose limit is lower than a piece of a file.
  if (answer.response?.status === 413) {
    return 'The server does not let 20 MB through at once. Whoever runs this instance can raise the limit, or put the file into the folder.'
  }
  if (answer.outcome === 'gone') {
    return 'Sending took too long or the server was restarted. Add the file again.'
  }
  if (answer.outcome === 'forgotten') {
    return 'Sending took too long or the server was restarted. The file may have been added all the same: look at the song before you add it again.'
  }
  if (answer.outcome === 'unknown') {
    return 'The server did not answer. The file may have been added all the same: look at the song before you add it again.'
  }
  if (ofFile && !answer.response) {
    return 'The connection was lost. Try again to go on where it stopped.'
  }

  return reasonOf(answer)
}

const sendingStatus: Record<SendingState, string> = {
  sending: 'Sending the file…',
  adding: 'The file is sent. Adding it to the song…',
  lost: 'The connection was lost. Trying again…',
  offline: 'You are offline. Sending goes on when you are back.',
}

const status = computed(() => {
  if (sending.value) {
    return sendingStatus[state.value]
  }

  return reading.value ? 'Reading title and artist from the file…' : stopped.value
})

const percent = new Intl.NumberFormat(undefined, { style: 'percent' })

async function goToSong() {
  open.value = false
  await openSong(made.value)
}
</script>

<template>
  <DetailDialog v-model:open="open" title="Add a file">
    <div v-if="kept" class="flex max-w-2xl flex-col items-start gap-4">
      <p role="alert" :class="alertVariants({ variant: 'destructive' })">{{ kept }}</p>
      <button
        v-if="made"
        ref="keptButton"
        type="button"
        :class="buttonVariants()"
        @click="goToSong"
      >
        Go to the song
      </button>
      <button
        v-else
        ref="keptButton"
        type="button"
        :class="buttonVariants({ variant: 'ghost' })"
        @click="open = false"
      >
        Done
      </button>
    </div>
    <form v-else ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <p v-if="made && !sending">The song is there now, without the file.</p>
      <div class="flex flex-col gap-1">
        <label :for="ids.file" class="font-semibold"
          >File<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <p :id="ids.fileHint" data-hint class="text-sm text-muted-foreground">
          A tab, track, video or document of at most 500&nbsp;MB.
        </p>
        <!-- Without accept: phones do not know the type of a .gp file and would not let the user choose it. -->
        <input
          :id="ids.file"
          ref="fileInput"
          name="file"
          type="file"
          required
          :class="fileInputClass"
          :disabled="sending"
          :aria-invalid="errors.file ? 'true' : undefined"
          :aria-describedby="errors.file ? `${ids.fileError} ${ids.fileHint}` : ids.fileHint"
          @change="pick"
        />
        <p v-if="errors.file" :id="ids.fileError" class="text-destructive">{{ errors.file }}</p>
      </div>
      <template v-if="asksNames">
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
            :readonly="sending"
            :aria-invalid="errors.title ? 'true' : undefined"
            :aria-describedby="errors.title ? ids.titleError : undefined"
          />
          <p v-if="errors.title" :id="ids.titleError" class="text-destructive">
            {{ errors.title }}
          </p>
        </div>
        <div class="flex flex-col gap-1">
          <label :for="ids.artist" class="font-semibold"
            >Artist<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <p :id="ids.artistHint" data-hint class="text-sm text-muted-foreground">
            The file goes to your song of this title and artist, or to a new one.
          </p>
          <input
            :id="ids.artist"
            ref="artistInput"
            v-model="artist"
            name="artist"
            type="text"
            autocomplete="off"
            required
            :class="inputClass"
            :readonly="sending"
            :aria-invalid="errors.artist ? 'true' : undefined"
            :aria-describedby="
              errors.artist ? `${ids.artistError} ${ids.artistHint}` : ids.artistHint
            "
          />
          <p v-if="errors.artist" :id="ids.artistError" class="text-destructive">
            {{ errors.artist }}
          </p>
        </div>
      </template>
      <div v-if="libraries.length > 1" class="flex flex-col gap-1">
        <label :for="ids.library" class="font-semibold">Library</label>
        <select
          :id="ids.library"
          v-model="library"
          name="library"
          :class="selectClass"
          :disabled="sending"
        >
          <option v-for="one in libraries" :key="one.id" :value="one.id">{{ one.name }}</option>
        </select>
      </div>
      <p v-else class="wrap-anywhere">The file goes into your library {{ libraries[0]?.name }}.</p>

      <div v-if="sending" class="flex items-center gap-3">
        <progress
          :value="sent"
          max="1"
          aria-label="Sent"
          class="h-3 min-w-0 flex-1 appearance-none overflow-hidden rounded-md border border-input bg-muted [&::-moz-progress-bar]:bg-primary [&::-webkit-progress-bar]:bg-muted [&::-webkit-progress-value]:bg-primary"
        />
        <span aria-hidden="true" class="tabular-nums">{{ percent.format(sent) }}</span>
      </div>
      <!-- Always there, so that it is read out. It leaves the numbers to the bar, as each would be read. -->
      <p role="status" :class="status ? '' : 'sr-only'">{{ status }}</p>

      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="sending" type="submit" :class="buttonVariants()">
          {{ failure ? 'Try again' : 'Add file' }}
        </button>
        <button
          type="button"
          :class="buttonVariants({ variant: 'ghost' })"
          @click="sending ? stopSending() : (open = false)"
        >
          {{ sending ? 'Stop sending' : 'Cancel' }}
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
