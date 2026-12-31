<script setup lang="ts">
import {
  type ComponentPublicInstance,
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  watch,
} from 'vue'
import { RouterLink, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import { kindLabels } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import UnreachableLibrary from '../components/library/UnreachableLibrary.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import { type Missing, nameOfLink } from '../components/songs/addresses'
import AddFile from '../components/songs/AddFile.vue'
import AddFromLibrary from '../components/songs/AddFromLibrary.vue'
import CorrectSong from '../components/songs/CorrectSong.vue'
import { nameOfEntry } from '../components/songs/entries'
import LinkForm from '../components/songs/LinkForm.vue'
import NoteForm from '../components/songs/NoteForm.vue'
import SiteLinks from '../components/songs/SiteLinks.vue'
import SongEntry from '../components/songs/SongEntry.vue'
import SongLink from '../components/songs/SongLink.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { useLedHere } from '../composables/openSong'
import { ask } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSearchSites } from '../composables/useSearchSites'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useSongChange } from '../composables/useSongChange'
import { useToasts } from '../composables/useToasts'
import { vUnavailable } from '../directives/unavailable'

defineOptions({ name: 'SongPage' })

// The song whose id is in the address (router.ts): everything that it has, and what it does not have, with the sites to
// look for it. The user changes all of it here. The router keeps the page when it goes from one song to another.
const props = defineProps<{ id: string }>()

type Song = components['schemas']['Song']
type Entry = components['schemas']['SongEntry']
type Link = components['schemas']['SongLink']

const api = useApi()
const router = useRouter()
const sessionEnded = useSessionEnded()
const ledHere = useLedHere()
const toasts = useToasts()

const song = shallowRef<Song | null>(null)
const notFound = ref(false)
const loadError = ref('')

const heading = ref<HTMLElement | null>(null)
const songsLink = ref<ComponentPublicInstance | null>(null)

// The dialog that adds a file, and whether loading the song again failed behind it.
const adding = ref(false)
let outdated = false

// load fetches the song of the address. A load that a newer one overtook changes nothing (latestLoad), and neither does
// one during which the server answered a change with the song (show). Behind the dialog that adds a file a failure leaves
// the song there, as the dialog goes on with it, and the song is loaded again when the dialog closes.
const load = latestLoad(async () => {
  const before = song.value
  const { data, response } = await ask(() =>
    api.GET('/api/v1/songs/{id}', { params: { path: { id: props.id } } }),
  )
  if (response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    if (song.value !== before) {
      return
    }
    // An address with something that is no id is refused with 400: there is no song at it either.
    notFound.value = response?.status === 404 || response?.status === 400
    if (!data && !notFound.value && song.value && adding.value) {
      outdated = true

      return
    }
    loadError.value = data || notFound.value ? '' : 'The song could not be loaded.'
    song.value = data ?? null
  }
})

// open loads the song that the page has come to. After an action that led here its title takes the focus.
async function open() {
  const led = ledHere(props.id)
  await load()
  if (led) {
    await focusHeading()
  }
}

onMounted(open)

const { retrying, retry } = useRetryLoad(
  load,
  () => heading.value,
  () => songsLink.value?.$el,
)

const {
  data: sites,
  loadError: sitesError,
  retrying: retryingSites,
  retry: retrySites,
} = useSearchSites(() => heading.value)
const searchWords = computed(() =>
  song.value ? [song.value.artist, song.value.title].filter(Boolean).join(' ') : '',
)

const { playing, play, close } = provideFilePlayer(() => heading.value)

watch(
  () => props.id,
  () => {
    void close()
    outdated = false
    editing.value = false
    adding.value = false
    asking.value = false
    correcting.value = false
    picking.value = false
    noting.value = false
    deleting.value = false
    detached.value = null
    song.value = null
    notFound.value = false
    loadError.value = ''

    return open()
  },
)

// The dialog that adds a link, whose kind starts with kind, or changes one.
const editing = ref(false)
const changing = shallowRef<Link>()
const kind = ref<Link['kind']>('tab')

function edit(link?: Link, start: Link['kind'] = 'tab') {
  changing.value = link
  kind.value = start
  editing.value = true
}

// The dialogs that correct the names, add something from the Library and change the note of an entry.
const correcting = ref(false)
const picking = ref(false)
const noting = ref(false)
const noted = shallowRef<Entry>()

function changeNote(entry: Entry) {
  noted.value = entry
  noting.value = true
}

// The question before a link is deleted.
const asking = ref(false)
const removing = shallowRef<Link>()
let trigger: HTMLElement | null = null

function askFirst(link: Link, button: HTMLElement) {
  trigger = button
  removing.value = link
  asking.value = true
}

// What was detached last, until the next change.
const detached = shallowRef<Entry | null>(null)
const undoButton = ref<HTMLElement | null>(null)

// put puts the song in the page that the server answered a change with, unless the user went to another one meanwhile.
function put(changed: Song): boolean {
  if (changed.id !== props.id) {
    return false
  }
  song.value = changed
  outdated = false
  detached.value = null
  failure.value = { at: '', reason: '' }

  return true
}

async function show(changed: Song) {
  if (put(changed)) {
    await focusHeading()
  }
}

// reload is for what is no more, such as a link or the song.
async function reload() {
  outdated = false
  detached.value = null
  await load()
  await focusHeading()
}

watch(adding, async (isOpen) => {
  if (!isOpen && outdated) {
    await reload()
  }
})

// The control that started a change can go with it.
const focusHeading = () =>
  focusAfterAction(
    () => heading.value,
    () => songsLink.value?.$el,
  )

const { busy, failure, change } = useSongChange(() => props.id, reload)

async function remove() {
  const link = removing.value!
  await change({
    at: link.id,
    failed: 'Deleting the link failed.',
    button: () => trigger,
    request: () =>
      api.DELETE('/api/v1/songs/{id}/links/{link_id}', {
        params: { path: { id: props.id, link_id: link.id } },
      }),
    async done(changed) {
      toasts.success('The link is deleted.')
      await show(changed)
    },
  })
}

const entryPath = (entry: Entry) => ({
  params: { path: { id: props.id, entry_id: entry.entry_id! } },
})

let left = false
onBeforeUnmount(() => {
  left = true
})

// detach asks nothing first, as undo brings back all that was lost. Where undo has no place any more, a toast says it.
async function detach(entry: Entry, button: HTMLElement) {
  await change({
    at: entry.entry_id!,
    failed: `Detaching ${nameOfEntry(entry)} failed.`,
    button: () => button,
    request: () => api.DELETE('/api/v1/songs/{id}/entries/{entry_id}', entryPath(entry)),
    async done(changed) {
      if (left || !put(changed)) {
        toasts.success(`${nameOfEntry(entry)} is detached from its song.`)
      } else {
        detached.value = entry
        await focusAfterAction(
          () => undoButton.value,
          () => heading.value,
        )
      }
    },
  })
}

async function undo() {
  const entry = detached.value!
  const name = nameOfEntry(entry)
  await change({
    at: 'undo',
    failed: `Attaching ${name} again failed.`,
    button: () => undoButton.value,
    request: () =>
      api.PUT('/api/v1/songs/{id}/entries/{entry_id}', {
        ...entryPath(entry),
        body: { note: entry.note },
      }),
    async done(changed) {
      toasts.success(`${name} is attached again.`)
      await show(changed)
    },
  })
}

// The question before the song is deleted, and what of it goes besides its names.
const deleting = ref(false)
const deleteButton = ref<HTMLElement | null>(null)
const lost = computed(() => {
  const links = song.value?.links.length ?? 0
  const notes = song.value?.entries.filter(({ note }) => note).length ?? 0
  const counted = [
    links && `${links} link${links === 1 ? '' : 's'}`,
    notes && `${notes} note${notes === 1 ? '' : 's'}`,
  ].filter(Boolean)

  if (!counted.length) {
    return ''
  }

  return `Its ${counted.join(' and ')} ${links + notes === 1 ? 'is' : 'are'} deleted, too.`
})

// removeSong leads to the songs, unless the user went elsewhere meanwhile. Back does not lead to a page that is no more.
async function removeSong() {
  const { id } = props
  const { title } = song.value!
  await change({
    at: 'song',
    failed: `Deleting ${title} failed.`,
    button: () => deleteButton.value,
    request: () => api.DELETE('/api/v1/songs/{id}', { params: { path: { id } } }),
    async done() {
      toasts.success(`${title} is deleted.`)
      const { name, params } = router.currentRoute.value
      if (name === 'song' && params.id === id) {
        await router.replace({ name: 'home' })
        await focusAfterAction(() => document.getElementById('songs-heading'))
      }
    },
  })
}

// What is said of a kind that the song does not have, and the line of its outline. The classes are written out whole, as
// Tailwind finds only whole names in the source.
const lacks: Record<Missing, { says: string; line: string }> = {
  tab: { says: 'You have no tab for this song.', line: 'border-kind-tab-line' },
  track: { says: 'You have no track for this song.', line: 'border-kind-track-line' },
  lesson: {
    says: 'You have no lesson for this song. A video, book or course counts as one, too.',
    line: 'border-kind-lesson-line',
  },
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <EmptyState
      v-if="notFound"
      title="Song not found"
      description="You have no song at this address. It may have been deleted."
    >
      <template #action
        ><RouterLink ref="songsLink" :to="{ name: 'home' }" :class="buttonVariants()"
          >Go to your songs</RouterLink
        ></template
      >
    </EmptyState>
    <LoadFailure v-else-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!song" text="Loading the song…" />

    <section v-else aria-labelledby="song-heading" class="flex flex-col gap-8">
      <div class="flex flex-col gap-4">
        <div class="flex flex-col gap-1">
          <h2 id="song-heading" ref="heading" tabindex="-1" class="title-page">{{ song.title }}</h2>
          <p class="wrap-anywhere text-muted-foreground">{{ song.artist || 'No artist' }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            v-if="song.artist && song.add_to.length"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="adding = true"
          >
            Add a file
          </button>
          <button type="button" :class="buttonVariants({ variant: 'outline' })" @click="edit()">
            Add a link
          </button>
          <button
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="picking = true"
          >
            Add from the Library
          </button>
        </div>
        <p v-if="!song.artist && song.add_to.length" class="text-muted-foreground">
          A song needs an artist before files can be added to it. “Correct” at the end of the page
          gives it one.
        </p>
      </div>

      <div v-if="song.unreachable_libraries.length" class="flex flex-col gap-4">
        <!-- Two libraries can have one name, so a library has no key but its place. -->
        <UnreachableLibrary
          v-for="(library, index) in song.unreachable_libraries"
          :key="index"
          :library="library"
        />
      </div>

      <div v-if="detached" data-detached class="flex flex-col gap-2">
        <p
          v-if="failure.at === 'undo'"
          role="alert"
          :class="alertVariants({ variant: 'destructive' })"
        >
          {{ failure.reason }}
        </p>
        <!-- No live region: the focus goes to the button, which is described by the words. -->
        <div :class="alertVariants({ variant: 'success' })">
          <p id="detached-words" class="min-w-0">
            {{ nameOfEntry(detached) }} is detached from this song. It stays in the Library.
          </p>
          <button
            ref="undoButton"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            aria-describedby="detached-words"
            @click="undo"
          >
            Undo
          </button>
        </div>
      </div>

      <section
        v-if="song.entries.length || song.links.length"
        aria-labelledby="have-heading"
        class="flex flex-col gap-3"
      >
        <h3 id="have-heading" class="title-section">What you have</h3>
        <ul
          role="list"
          aria-labelledby="have-heading"
          class="grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          <SongEntry
            v-for="entry in song.entries"
            :key="entry.entry_id!"
            :entry="entry"
            :busy="busy"
            :failure="failure.at === entry.entry_id ? failure.reason : ''"
            @note="changeNote(entry)"
            @detach="(button) => detach(entry, button)"
          />
          <SongLink
            v-for="link in song.links"
            :key="link.id"
            :link="link"
            :busy="busy"
            :failure="failure.at === link.id ? failure.reason : ''"
            @change="edit(link)"
            @remove="(button) => askFirst(link, button)"
          />
        </ul>
      </section>

      <section
        v-if="song.missing.length"
        aria-labelledby="missing-heading"
        class="flex flex-col gap-3"
      >
        <h3 id="missing-heading" class="title-section">What is missing</h3>
        <LoadFailure
          v-if="sitesError"
          :message="sitesError"
          :busy="retryingSites"
          @retry="retrySites"
        />
        <ul
          role="list"
          aria-labelledby="missing-heading"
          class="grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          <li
            v-for="lacking in song.missing"
            :key="lacking"
            data-missing
            :class="[
              'flex min-w-0 flex-col items-start gap-2 rounded-lg border-2 border-dashed p-4 text-foreground',
              lacks[lacking].line,
            ]"
          >
            <p class="text-sm font-semibold">{{ kindLabels[lacking].name }}</p>
            <p>{{ lacks[lacking].says }}</p>
            <SiteLinks v-if="sites" :sites="sites" :words="searchWords" :missing="lacking" />
            <button
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Add a link to a ${lacking}`"
              @click="edit(undefined, lacking)"
            >
              Add a link
            </button>
          </li>
        </ul>
      </section>

      <div class="flex flex-col gap-2">
        <p
          v-if="failure.at === 'song'"
          role="alert"
          :class="alertVariants({ variant: 'destructive' })"
        >
          {{ failure.reason }}
        </p>
        <div class="flex flex-wrap gap-2">
          <button
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="correcting = true"
          >
            Correct
          </button>
          <button
            ref="deleteButton"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="deleting = true"
          >
            Delete song
          </button>
        </div>
      </div>

      <MediaPlayer v-if="playing" :file="playing" @play="play" @close="close" />
    </section>

    <AddFile
      v-model:open="adding"
      :libraries="song?.add_to ?? []"
      :song="id"
      @saved="show"
      @stale="reload"
    />
    <LinkForm
      v-model:open="editing"
      :song="id"
      :link="changing"
      :kind="kind"
      @saved="show"
      @gone="reload"
    />
    <ConfirmDialog
      v-model:open="asking"
      :title="`Delete ${removing ? nameOfLink(removing) : 'this link'}?`"
      confirm="Delete link"
      @confirm="remove"
    >
      The link and its address are deleted from this song.
    </ConfirmDialog>
    <!-- One of each for a song: an answer that comes after the user went to another one finds its dialog gone. -->
    <CorrectSong
      :key="`correct-${id}`"
      v-model:open="correcting"
      :song="song"
      @saved="show"
      @gone="reload"
    />
    <AddFromLibrary
      :key="`add-${id}`"
      v-model:open="picking"
      :song="id"
      :has="song?.entries.map((entry) => entry.entry_id!) ?? []"
      @saved="show"
      @gone="reload"
    />
    <NoteForm
      :key="`note-${id}`"
      v-model:open="noting"
      :song="id"
      :entry="noted"
      @saved="show"
      @gone="reload"
    />
    <ConfirmDialog
      v-model:open="deleting"
      :title="`Delete ${song?.title}?`"
      confirm="Delete song"
      @confirm="removeSong"
    >
      {{ lost }} All files stay in their folders and in the Library. The song does not come back by
      itself.
    </ConfirmDialog>
  </div>
</template>
