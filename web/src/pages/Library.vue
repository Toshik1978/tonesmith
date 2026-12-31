<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import type { components } from '../api/schema'
import EmptyState from '../components/EmptyState.vue'
import { entryKinds, pluralOf, type EntryKind } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import EntryForm from '../components/library/EntryForm.vue'
import ResultRow from '../components/library/ResultRow.vue'
import UnreachableLibrary from '../components/library/UnreachableLibrary.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import SearchField from '../components/SearchField.vue'
import ShowMore from '../components/ShowMore.vue'
import { buttonVariants } from '../components/ui/button'
import { selectClass } from '../components/ui/field'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { ask } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSearchWords } from '../composables/useSearchWords'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useShowMore } from '../composables/useShowMore'

defineOptions({ name: 'LibraryPage' })

// What is searched for is in the address (router.ts), so that Back, a reload and a shared address work: q is the words
// and kind the one kind to list, each empty for all. The page changes the address, and a change of it searches.
const props = defineProps<{ q: string; kind: EntryKind | '' }>()

// Found is what the server found, with what it was asked for: the list stays while the next search runs.
interface Found {
  q: string
  kind: EntryKind | ''
  results: components['schemas']['LibraryResult'][]
  // cursor is where the next results start; empty when there are no more.
  cursor: string
  hasLibraries: boolean
  unreachable: components['schemas']['LibraryUnreachable'][]
}

const api = useApi()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()

const id = useId()
const heading = ref<HTMLElement | null>(null)
const kindField = ref<HTMLSelectElement | null>(null)
const list = ref<HTMLElement | null>(null)
const addButton = ref<HTMLElement | null>(null)

// What is played goes on while other words are searched.
const { playing, play, close } = provideFilePlayer(() => heading.value)

// null until the first answer, and after a failure.
const found = shallowRef<Found | null>(null)
// A new object for each failure, so that a second one is told again.
const failure = shallowRef<{ message: string } | null>(null)
// Why the server refuses the words, which no other try can help.
const wordsError = ref('')

async function fetchPage(q: string, kind: EntryKind | '', cursor?: string) {
  const answer = await ask(() =>
    api.GET('/api/v1/library/entries', {
      params: { query: { q: q || undefined, kind: kind || undefined, cursor } },
    }),
  )
  if (answer.response?.status === 401) {
    await sessionEnded()
  }

  return answer
}

// load searches for what the address says. A search that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { q, kind } = props
  const answer = await fetchPage(q, kind)

  return () => {
    const { data } = answer
    moreError.value = ''
    wordsError.value = fieldErrors(answer.error).q ?? ''
    failure.value =
      data || wordsError.value ? null : { message: 'The Library could not be loaded.' }
    found.value = data
      ? {
          q,
          kind,
          results: data.results,
          cursor: data.next_cursor ?? '',
          hasLibraries: data.has_libraries,
          unreachable: data.unreachable_libraries,
        }
      : null
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

// addressOf is the address of a search for the words in the field.
function addressOf(kind: EntryKind | '') {
  const q = take()

  return { name: 'library', query: { ...(q && { q }), ...(kind && { kind }) } }
}

// Typing replaces the entry of the history, so that Back does not go through it letter by letter.
const { words, take, typed, submit } = useSearchWords(() => props.q, {
  search: () => router.replace(addressOf(props.kind)),
  again: load,
})

watch([() => props.q, () => props.kind], load)

const chosenKind = computed({
  get: () => props.kind,
  set: (kind) => router.push(addressOf(kind)),
})

// showAllKinds takes the choice back. Its button goes with the answer, so the focus goes to the choice.
function showAllKinds() {
  chosenKind.value = ''
  kindField.value?.focus()
}

const { loadingMore, moreError, showMore } = useShowMore({
  async next() {
    const before = found.value!
    const { data } = await fetchPage(before.q, before.kind, before.cursor)

    return data
      ? () => {
          found.value = {
            ...before,
            results: [...before.results, ...data.results],
            cursor: data.next_cursor ?? '',
          }
        }
      : null
  },
  loaded: () => found.value,
  count: () => found.value?.results.length ?? 0,
  failed: 'The next results could not be loaded. Try again.',
})

// The form for a book that the user has on paper.
const adding = ref(false)

// reload lists again after a book was added. The button of the empty page goes then, so the focus goes to the other.
async function reload() {
  await load()
  await focusAfterAction(
    () => addButton.value,
    () => heading.value,
  )
}

const number = new Intl.NumberFormat()

// empty says why nothing is listed.
const empty = computed(() => {
  if (!found.value || found.value.results.length > 0) {
    return null
  }

  const { q, kind, hasLibraries } = found.value
  if (!q && !kind && !hasLibraries) {
    return {
      title: 'No library yet',
      description:
        'Add the books that you have on paper. An administrator connects folders of the server to your account, and what is in them appears here as well.',
    }
  }

  const nothing = kind ? `No ${pluralOf(kind).toLowerCase()}` : 'Nothing'
  if (q) {
    return {
      title: `${nothing} found for “${q}”`,
      description: 'Check the words, or search for fewer of them.',
    }
  }

  return {
    title: `${nothing} in the Library${kind ? '' : ' yet'}`,
    description: hasLibraries
      ? 'ToneSmith may still be reading your folders. What it finds is here when you come back.'
      : 'What is in the folders that an administrator connects to your account appears here.',
  }
})

// summary says what is listed, for the page and for a screen reader.
const summary = computed(() => {
  if (!found.value) {
    return wordsError.value
  }
  if (empty.value) {
    return empty.value.title
  }

  const { q, kind, results, cursor } = found.value
  const one = results.length === 1
  const any = q ? ['result', 'results'] : ['entry', 'entries']
  const [single, several] = kind ? [kind, pluralOf(kind).toLowerCase()] : any
  const count = `${number.format(results.length)} ${one ? single : several}`
  const query = q ? ` for “${q}”` : ''

  return `${cursor ? 'The first ' : ''}${count}${query}`
})
</script>

<template>
  <section aria-labelledby="library-heading" class="flex flex-col gap-4">
    <h2 id="library-heading" ref="heading" tabindex="-1" class="title-page">Library</h2>
    <div>
      <button
        ref="addButton"
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        @click="adding = true"
      >
        Add a paper book
      </button>
    </div>

    <form
      role="search"
      aria-labelledby="library-heading"
      class="flex flex-col gap-4 md:flex-row md:items-start"
      novalidate
      @submit.prevent="submit"
    >
      <SearchField
        v-model="words"
        class="flex-1"
        hint="Titles, people, descriptions and names of files."
        :error="wordsError"
        @typed="typed"
      />
      <!-- Beside the field, with the space that its hint takes above. -->
      <div class="flex flex-col gap-1 md:w-48 md:pt-6">
        <label :for="`${id}-kind`" class="font-semibold">Kind</label>
        <select :id="`${id}-kind`" ref="kindField" v-model="chosenKind" :class="selectClass">
          <option value="">All kinds</option>
          <option v-for="entryKind in entryKinds" :key="entryKind" :value="entryKind">
            {{ pluralOf(entryKind) }}
          </option>
        </select>
      </div>
    </form>

    <LoadFailure
      v-if="failure"
      :message="failure.message"
      :told="failure"
      :busy="retrying"
      @retry="retry"
    />
    <LoadingMessage v-else-if="!found && !wordsError" text="Loading the Library…" />

    <!-- Two libraries can have one name, so a library has no key but its place. -->
    <UnreachableLibrary
      v-for="(library, index) in found?.unreachable"
      :key="index"
      :library="library"
    />

    <!-- Always in the page, so that new words are read out. An empty list has them as its title. -->
    <p
      role="status"
      data-found
      :class="found && !empty ? 'text-sm wrap-anywhere text-muted-foreground' : 'sr-only'"
    >
      {{ summary }}
    </p>

    <EmptyState v-if="empty" :level="3" :title="empty.title" :description="empty.description">
      <template v-if="!found!.q && !found!.kind" #action>
        <div class="flex flex-wrap justify-center gap-2">
          <button type="button" :class="buttonVariants()" @click="adding = true">
            Add a paper book
          </button>
          <RouterLink
            v-if="!found!.hasLibraries && session.user.value?.is_admin"
            :to="{ name: 'admin-libraries' }"
            :class="buttonVariants({ variant: 'outline' })"
            >Connect a folder</RouterLink
          >
        </div>
      </template>
      <template v-else-if="found!.kind" #action>
        <button type="button" :class="buttonVariants({ variant: 'outline' })" @click="showAllKinds">
          {{ found!.q ? 'Search all kinds' : 'Show all kinds' }}
        </button>
      </template>
    </EmptyState>

    <template v-else-if="found">
      <ul
        ref="list"
        role="list"
        aria-labelledby="library-heading"
        data-results
        class="rounded-lg border border-border"
      >
        <!-- Results are only added at the end, and a file without an entry has no id. -->
        <ResultRow v-for="(result, index) in found.results" :key="index" :result="result" />
      </ul>
      <ShowMore
        :more="found.cursor !== ''"
        :busy="loadingMore"
        :error="moreError"
        @show="
          (button) =>
            showMore(
              () => button,
              () => list,
              () => heading,
            )
        "
      />
    </template>

    <MediaPlayer v-if="playing" :file="playing" @play="play" @close="close" />
    <EntryForm v-model:open="adding" :reload="reload" />
  </section>
</template>
