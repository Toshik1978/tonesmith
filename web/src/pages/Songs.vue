<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import type { components } from '../api/schema'
import EmptyState from '../components/EmptyState.vue'
import { canBeSong } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import ResultRow from '../components/library/ResultRow.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import SearchField from '../components/SearchField.vue'
import ShowMore from '../components/ShowMore.vue'
import AddFile from '../components/songs/AddFile.vue'
import NewSong from '../components/songs/NewSong.vue'
import SiteLinks from '../components/songs/SiteLinks.vue'
import SongRow from '../components/songs/SongRow.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { linkClass } from '../components/ui/link'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { ask, type PageAnswer } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useMakeSong } from '../composables/useMakeSong'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSearchSites } from '../composables/useSearchSites'
import { useSearchWords } from '../composables/useSearchWords'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useShowMore } from '../composables/useShowMore'
import { vUnavailable } from '../directives/unavailable'

defineOptions({ name: 'SongsPage' })

// The start page: the songs of the user, before a search those that they opened last and all of them. A search, whose
// words q are in the address (router.ts), finds songs and below them what else the Library has. Below these stand the
// sites to look further, "New song" and "Add a file".
const props = defineProps<{ q: string }>()

type Song = components['schemas']['SongSummary']
type Result = components['schemas']['LibrarySearchResult']

// Listed is a list of which the server gives a page at a time; an empty cursor says that there is no more.
interface Listed<T> {
  items: T[]
  cursor: string
}

const api = useApi()
const router = useRouter()
const sessionEnded = useSessionEnded()

const id = useId()
const heading = ref<HTMLElement | null>(null)
const songList = ref<HTMLElement | null>(null)
const resultList = ref<HTMLElement | null>(null)

// What is played goes on while other words are searched.
const { playing, play, close } = provideFilePlayer(() => heading.value)

// What was asked for with what is shown, which stays while the next search runs; null until the first answer, and after
// a failure.
const found = shallowRef<{ q: string } | null>(null)
const recent = shallowRef<Song[]>([])
const songs = shallowRef<Listed<Song>>({ items: [], cursor: '' })
// The libraries to which the user may add files.
const addTo = shallowRef<components['schemas']['LibraryName'][]>([])
// null when there was no search, or the Library failed.
const results = shallowRef<Listed<Result> | null>(null)
// A new object for each failure, so that a second one is told again.
const failure = shallowRef<{ message: string } | null>(null)
// Why the server refuses the words, which no other try can help.
const wordsError = ref('')

async function answered<T>(request: () => Promise<PageAnswer<T>>) {
  const answer = await ask(request)
  if (answer.response?.status === 401) {
    await sessionEnded()
  }

  return answer
}

const fetchSongs = (q: string, cursor?: string) =>
  answered(() => api.GET('/api/v1/songs', { params: { query: { q: q || undefined, cursor } } }))

const fetchResults = (q: string, cursor?: string) =>
  answered(() => api.GET('/api/v1/library/entries', { params: { query: { q, cursor } } }))

// besides leaves out the results that belong to one of the songs that are shown.
const besides = (all: Result[], shown: Song[]) =>
  all.filter((result) => !result.songs.some((of) => shown.some((song) => song.id === of.id)))

// resultsFrom goes on from a page of the Library until there is something to show besides the songs, or no more.
async function resultsFrom(q: string, first: ReturnType<typeof fetchResults>, shown: () => Song[]) {
  const items: Result[] = []
  for (let page = first; ;) {
    const { data } = await page
    if (!data) {
      return null
    }

    items.push(...data.results)
    const cursor = data.next_cursor ?? ''
    if (!cursor || besides(items, shown()).length > 0) {
      return { items, cursor }
    }
    page = fetchResults(q, cursor)
  }
}

// load asks for what the address says, songs and Library side by side. A search that a newer one overtook changes
// nothing (latestLoad).
const load = latestLoad(async () => {
  const { q } = props
  const firstResults = q ? fetchResults(q) : null
  const [answer, last] = await Promise.all([
    fetchSongs(q),
    q ? null : answered(() => api.GET('/api/v1/songs/recent')),
  ])
  const { data } = answer
  const fromLibrary =
    data && firstResults ? await resultsFrom(q, firstResults, () => data.songs) : null

  return () => {
    songsMore.moreError.value = ''
    resultsMore.moreError.value = ''
    wordsError.value = fieldErrors(answer.error).q ?? ''
    failure.value = null

    if (!data || (last && !last.data)) {
      found.value = null
      if (!wordsError.value) {
        failure.value = { message: 'The songs could not be loaded.' }
      }

      return
    }

    found.value = { q }
    recent.value = last?.data?.songs ?? []
    songs.value = { items: data.songs, cursor: data.next_cursor ?? '' }
    addTo.value = data.add_to
    results.value = fromLibrary
    if (q && !fromLibrary) {
      failure.value = { message: 'The Library could not be searched.' }
    }
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

// Typing replaces the entry of the history, so that Back does not go through it letter by letter.
const { words, take, typed, submit } = useSearchWords(() => props.q, {
  search() {
    const q = take()

    return router.replace({ name: 'home', query: q ? { q } : {} })
  },
  again: load,
})

watch(() => props.q, load)

const {
  data: sites,
  loadError: sitesError,
  retrying: retryingSites,
  retry: retrySites,
} = useSearchSites(() => heading.value)

// What is looked for elsewhere is what stands in the field, also while the search for it has not started.
const typedWords = computed(() => words.value.trim())
const adding = ref(false)
const addingFile = ref(false)

// reload is for what is no more, or changed while a dialog was open. The control that had the focus can go with it.
async function reload() {
  await load()
  await focusAfterAction(() => heading.value)
}

const { busy: making, failure: makeFailure, makeSong } = useMakeSong(() => props.q, reload)

const songsMore = useShowMore({
  async next() {
    const { data } = await fetchSongs(found.value!.q, songs.value.cursor)

    return data
      ? () => {
          songs.value = {
            items: [...songs.value.items, ...data.songs],
            cursor: data.next_cursor ?? '',
          }
        }
      : null
  },
  loaded: () => found.value,
  count: () => songs.value.items.length,
  failed: 'The next songs could not be loaded. Try again.',
})

const inLibrary = computed(() => besides(results.value?.items ?? [], songs.value.items))

const resultsMore = useShowMore({
  async next() {
    const { q } = found.value!
    const page = await resultsFrom(
      q,
      fetchResults(q, results.value!.cursor),
      () => songs.value.items,
    )

    return (
      page &&
      (() => {
        results.value = { items: [...results.value!.items, ...page.items], cursor: page.cursor }
      })
    )
  },
  loaded: () => found.value,
  count: () => inLibrary.value.length,
  failed: 'The next results could not be loaded. Try again.',
})

const number = new Intl.NumberFormat()

// counted says how many are listed, as in "the first 50 songs".
const counted = (count: number, isFirst: boolean, one: string) =>
  `${isFirst ? 'the first ' : ''}${number.format(count)} ${one}${count === 1 ? '' : 's'}`

const nothingFound = computed(
  () =>
    found.value?.q &&
    results.value &&
    !results.value.cursor &&
    songs.value.items.length + inLibrary.value.length === 0,
)

// summary says what is listed, for the page and for a screen reader.
const summary = computed(() => {
  if (!found.value) {
    return wordsError.value
  }

  const { q } = found.value
  const { items, cursor } = songs.value
  if (!q) {
    return items.length ? capitalized(counted(items.length, cursor !== '', 'song')) : 'No songs yet'
  }
  if (nothingFound.value) {
    return `Nothing found for “${q}”`
  }

  const ofSongs = items.length ? counted(items.length, cursor !== '', 'song') : 'no songs'
  if (!inLibrary.value.length) {
    return `${capitalized(ofSongs)} for “${q}”`
  }

  const others = counted(inLibrary.value.length, results.value!.cursor !== '', 'result')

  return `${capitalized(ofSongs)}${items.length ? ' and' : ', but'} ${others} in the Library for “${q}”`
})

const capitalized = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)
</script>

<template>
  <section aria-labelledby="songs-heading" class="flex flex-col gap-4">
    <h2 id="songs-heading" ref="heading" tabindex="-1" class="title-page">Songs</h2>

    <form role="search" aria-labelledby="songs-heading" novalidate @submit.prevent="submit">
      <SearchField
        v-model="words"
        hint="A title or an artist. What else the Library has is listed below the songs."
        :error="wordsError"
        @typed="typed"
      />
    </form>

    <LoadingMessage v-if="!found && !failure && !wordsError" text="Loading the songs…" />

    <!-- Always in the page, so that new words are read out. An empty list has them as its title. -->
    <p
      role="status"
      data-found
      :class="
        found && !nothingFound && (found.q || songs.items.length)
          ? 'text-sm wrap-anywhere text-muted-foreground'
          : 'sr-only'
      "
    >
      {{ summary }}
    </p>

    <template v-if="found">
      <div v-if="!found.q" class="flex flex-wrap gap-2">
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="adding = true"
        >
          New song
        </button>
        <button
          v-if="addTo.length"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="addingFile = true"
        >
          Add a file
        </button>
      </div>
      <EmptyState
        v-if="nothingFound"
        :level="3"
        :title="`Nothing found for “${found.q}”`"
        description="Check the words, or search for fewer of them."
      />
      <EmptyState
        v-else-if="!found.q && !songs.items.length"
        :level="3"
        title="No songs yet"
        description="A tab, track, video or sheet in the folder Songs/artist/title of a library becomes a song by itself, and so does a file such as Songs/The Placeholders/Long Road.gp. You can also add one yourself with New song. What else you have is in the Library."
      >
        <template #action>
          <div class="flex flex-col items-center gap-3">
            <p>
              Songs in another folder? Say so under
              <RouterLink :to="{ name: 'to-sort' }" :class="linkClass">To sort</RouterLink>.
            </p>
            <RouterLink :to="{ name: 'library' }" :class="buttonVariants()"
              >Go to the Library</RouterLink
            >
          </div>
        </template>
      </EmptyState>

      <section v-if="recent.length" :aria-labelledby="`${id}-recent`" class="flex flex-col gap-3">
        <h3 :id="`${id}-recent`" class="title-section">Opened last</h3>
        <ul role="list" :aria-labelledby="`${id}-recent`" class="rounded-lg border border-border">
          <SongRow v-for="song in recent" :key="song.id" :song="song" />
        </ul>
      </section>

      <section
        v-if="songs.items.length"
        :aria-labelledby="`${id}-songs`"
        class="flex flex-col gap-3"
      >
        <h3 :id="`${id}-songs`" class="title-section">
          {{ found.q ? 'Matching songs' : 'All songs' }}
        </h3>
        <ul
          ref="songList"
          role="list"
          :aria-labelledby="`${id}-songs`"
          class="rounded-lg border border-border"
        >
          <SongRow v-for="song in songs.items" :key="song.id" :song="song" />
        </ul>
        <ShowMore
          label="Show more songs"
          :more="songs.cursor !== ''"
          :busy="songsMore.loadingMore.value"
          :error="songsMore.moreError.value"
          @show="
            (button) =>
              songsMore.showMore(
                () => button,
                () => songList,
                () => heading,
              )
          "
        />
      </section>
    </template>

    <LoadFailure
      v-if="failure"
      :message="failure.message"
      :told="failure"
      :busy="retrying"
      @retry="retry"
    />

    <section
      v-if="found && results && (inLibrary.length || results.cursor)"
      :aria-labelledby="`${id}-library`"
      class="flex flex-col gap-3"
    >
      <h3 :id="`${id}-library`" class="title-section">In the Library</h3>
      <ul
        v-if="inLibrary.length"
        ref="resultList"
        role="list"
        :aria-labelledby="`${id}-library`"
        data-results
        class="rounded-lg border border-border"
      >
        <!-- A file without an entry has no id but its own. -->
        <ResultRow
          v-for="result in inLibrary"
          :key="result.entry_id ?? result.single_file?.id"
          :result="result"
        >
          <p v-for="song in result.songs" :key="song.id" data-of-song class="text-sm wrap-anywhere">
            Song:
            <RouterLink :to="{ name: 'song', params: { id: song.id } }" :class="linkClass">{{
              song.title
            }}</RouterLink><template v-if="song.artist">, {{ song.artist }}</template>
          </p>
          <div
            v-if="result.entry_id && !result.songs.length && canBeSong(result.kind)"
            class="flex flex-col items-start gap-2"
          >
            <p
              v-if="makeFailure.at === result.entry_id"
              role="alert"
              :class="alertVariants({ variant: 'destructive' })"
            >
              {{ makeFailure.reason }}
            </p>
            <button
              v-unavailable="making"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Make it a song: ${result.title}`"
              @click="
                makeSong(
                  { id: result.entry_id, title: result.title },
                  $event.currentTarget as HTMLElement,
                )
              "
            >
              Make it a song
            </button>
          </div>
        </ResultRow>
      </ul>
      <ShowMore
        label="Show more from the Library"
        :more="results.cursor !== ''"
        :busy="resultsMore.loadingMore.value"
        :error="resultsMore.moreError.value"
        @show="
          (button) =>
            resultsMore.showMore(
              () => button,
              () => resultList,
              () => heading,
            )
        "
      />
    </section>

    <section
      v-if="found?.q && typedWords"
      :aria-labelledby="`${id}-elsewhere`"
      class="flex flex-col items-start gap-3"
    >
      <h3 :id="`${id}-elsewhere`" class="title-section">Not what you want?</h3>
      <p class="wrap-anywhere">
        {{ sites?.length ? 'Look for it on a site, or make' : 'Make' }} a new song and keep with it
        what you find.
      </p>
      <LoadFailure
        v-if="sitesError"
        :message="sitesError"
        :busy="retryingSites"
        @retry="retrySites"
      />
      <SiteLinks v-if="sites" :sites="sites" :words="typedWords" />
      <div class="flex flex-wrap gap-2">
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="adding = true"
        >
          New song
        </button>
        <button
          v-if="addTo.length"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="addingFile = true"
        >
          Add a file
        </button>
      </div>
    </section>

    <NewSong v-model:open="adding" :words="typedWords" />
    <AddFile v-model:open="addingFile" :libraries="addTo" @stale="reload" />

    <MediaPlayer v-if="playing" :file="playing" @play="play" @close="close" />
  </section>
</template>
