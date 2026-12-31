<script setup lang="ts">
import { type ComponentPublicInstance, computed, onMounted, ref, shallowRef, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import { kindLabels } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import UnreachableLibrary from '../components/library/UnreachableLibrary.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import type { Missing } from '../components/songs/addresses'
import AddFile from '../components/songs/AddFile.vue'
import LinkForm from '../components/songs/LinkForm.vue'
import SiteLinks from '../components/songs/SiteLinks.vue'
import SongEntry from '../components/songs/SongEntry.vue'
import SongLink from '../components/songs/SongLink.vue'
import { buttonVariants } from '../components/ui/button'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { useLedHere } from '../composables/openSong'
import { ask, reasonOf } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSearchSites } from '../composables/useSearchSites'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useToasts } from '../composables/useToasts'

defineOptions({ name: 'SongPage' })

// The song whose id is in the address (router.ts): everything that it has, and what it does not have, with the sites to
// look for it. The router keeps the page when it goes from one song to another.
const props = defineProps<{ id: string }>()

type Song = components['schemas']['Song']
type Link = components['schemas']['SongLink']

const api = useApi()
const sessionEnded = useSessionEnded()
const ledHere = useLedHere()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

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

// The question before a link is deleted, and why the server did not delete one.
const asking = ref(false)
const removing = shallowRef<Link>()
const busy = ref(false)
const failure = ref({ link: '', reason: '' })
let trigger: HTMLElement | null = null

function askFirst(link: Link, button: HTMLElement) {
  trigger = button
  removing.value = link
  asking.value = true
}

// show puts the song in the page that the server answered a change with, unless the user went to another one meanwhile.
async function show(changed: Song) {
  if (changed.id === props.id) {
    song.value = changed
    outdated = false
    failure.value = { link: '', reason: '' }
    await focusHeading()
  }
}

// reload is for what is no more, such as a link or the song.
async function reload() {
  outdated = false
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

async function remove() {
  const link = removing.value!
  const id = props.id
  busy.value = true
  failure.value = { link: '', reason: '' }
  const answer = await ask(() =>
    api.DELETE('/api/v1/songs/{id}/links/{link_id}', {
      params: { path: { id, link_id: link.id } },
    }),
  )
  busy.value = false

  if (answer.data) {
    toasts.success('The link is deleted.')
    await show(answer.data)
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Deleting the link failed.', { closed: id !== props.id })) {
    if (answer.error?.code === 'not_found') {
      toasts.error(reasonOf(answer))
      await reload()
    } else {
      failure.value = { link: link.id, reason: reasonOf(answer) }
      await focusAfterAction(() => trigger)
    }
  }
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
        </div>
        <p v-if="!song.artist && song.add_to.length" class="text-muted-foreground">
          A song needs an artist before files can be added to it.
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
          <SongEntry v-for="entry in song.entries" :key="entry.entry_id!" :entry="entry" />
          <SongLink
            v-for="link in song.links"
            :key="link.id"
            :link="link"
            :busy="busy"
            :failure="failure.link === link.id ? failure.reason : ''"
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
      :title="`Delete ${removing?.name || 'this link'}?`"
      confirm="Delete link"
      @confirm="remove"
    >
      The link and its address are deleted from this song.
    </ConfirmDialog>
  </div>
</template>
