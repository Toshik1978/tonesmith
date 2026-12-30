<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import EmptyState from '../components/EmptyState.vue'
import { kindLabels } from '../components/library/kinds'
import LossDialog from '../components/library/LossDialog.vue'
import PathName from '../components/library/PathName.vue'
import SharedBadge from '../components/library/SharedBadge.vue'
import SortDialog from '../components/library/SortDialog.vue'
import type { Place } from '../components/library/sorting'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { linkClass } from '../components/ui/link'
import { focusAfterAction } from '../composables/focusAfterAction'
import { pagedList } from '../composables/pagedList'
import { ask, type PageAnswer } from '../composables/pageRequest'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useUndo } from '../composables/useUndo'
import { useUnsorted } from '../composables/useUnsorted'
import { vUnavailable } from '../directives/unavailable'

defineOptions({ name: 'ToSortPage' })

type Item = components['schemas']['LibraryUnsortedItem']
type Placement = components['schemas']['LibraryPlacement']

const api = useApi()
const sessionEnded = useSessionEnded()
const unsorted = useUnsorted()

const id = useId()
const heading = ref<HTMLElement | null>(null)
const decidedHeading = ref<HTMLElement | null>(null)
const itemList = ref<HTMLElement | null>(null)
const decidedList = ref<HTMLElement | null>(null)
const moreItems = ref<HTMLElement | null>(null)
const moreDecisions = ref<HTMLElement | null>(null)

// How many items wait, and how many libraries the user sorts, as the last answer said.
const total = ref(0)
const libraries = ref(0)

async function answered<T>(request: () => Promise<PageAnswer<T>>) {
  const { data, response } = await ask(request)
  if (response?.status === 401) {
    await sessionEnded()
  }

  return data
}

const waiting = pagedList<Item>(
  async (cursor) => {
    const data = await answered(() =>
      api.GET('/api/v1/library/unsorted', { params: { query: { cursor } } }),
    )
    if (!data) {
      return null
    }

    return {
      items: data.items,
      cursor: data.next_cursor ?? '',
      commit() {
        total.value = data.total
        libraries.value = data.libraries
        unsorted.set(data.total)
      },
    }
  },
  {
    load: 'What waits could not be loaded.',
    more: 'The next items could not be loaded. Try again.',
  },
)

const decided = pagedList<Placement>(
  async (cursor) => {
    const data = await answered(() =>
      api.GET('/api/v1/library/placements', { params: { query: { cursor } } }),
    )

    return data ? { items: data.placements, cursor: data.next_cursor ?? '' } : null
  },
  {
    load: 'What was decided could not be loaded.',
    more: 'The next decisions could not be loaded. Try again.',
  },
)

const load = async () => {
  await Promise.all([waiting.load(), decided.load()])
}
onMounted(load)

const retryWaiting = useRetryLoad(waiting.load, () => heading.value)
const retryDecided = useRetryLoad(
  decided.load,
  () => decidedHeading.value,
  () => heading.value,
)

const number = new Intl.NumberFormat()

// status says how much waits, for the page and for a screen reader.
function status() {
  const listed = waiting.items.value
  if (!listed) {
    return ''
  }
  if (listed.length === 0) {
    return 'Nothing to sort'
  }
  const all =
    total.value === 1
      ? '1 item waits to be sorted.'
      : `${number.format(total.value)} items wait to be sorted.`

  return waiting.cursor.value ? `${all} The first ${number.format(listed.length)} are listed.` : all
}

const words = {
  tab: ['tab', 'tabs'],
  track: ['track', 'tracks'],
  video: ['video', 'videos'],
  document: ['document', 'documents'],
  ebook: ['e-book', 'e-books'],
  other: ['other file', 'other files'],
} as const
const kinds = Object.keys(words) as (keyof typeof words)[]

const contentsOf = ({ files }: Item) =>
  kinds
    .filter((kind) => files[kind] > 0)
    .map((kind) => `${number.format(files[kind])} ${words[kind][files[kind] === 1 ? 0 : 1]}`)
    .join(', ')

// namesOf are the first few files of a folder. A file has its name already.
function namesOf({ is_folder, files, names }: Item) {
  if (!is_folder) {
    return ''
  }
  const count = kinds.reduce((sum, kind) => sum + files[kind], 0)

  return `${count > names.length ? 'Such as ' : ''}${names.join(', ')}`
}

// becameOf says what a decision made of its folder or file; before the name of the entry when there is one.
function becameOf({ choice, entry }: Placement) {
  switch (choice) {
    case 'entry':
      return 'Belongs to:'
    case 'single':
      return 'Kept as single entries'
    case 'left_out':
      return 'Left out'
    default:
      return `New ${kindLabels[entry?.kind ?? choice].name.toLowerCase()}:`
  }
}

// The item in the dialog.
const place = ref<Place | null>(null)
const sorting = ref(false)

function sort({ library_id, path, is_folder, files, shared }: Item) {
  const file_kind = is_folder ? null : kinds.find((kind) => files[kind] > 0)!
  place.value = { library_id, path, shared, file_kind }
  sorting.value = true
}

// The button that opened the dialog goes with the item.
async function reload() {
  await load()
  await focusAfterAction(() => heading.value)
}

const { busy, failure, undo, asking, goOn } = useUndo(load)

async function takeBack({ library_id, path }: Placement, event: Event) {
  const button = event.currentTarget as HTMLElement
  await undo(library_id, path)
  await focusAfterAction(
    () => button,
    () => decidedHeading.value,
    () => heading.value,
  )
}
</script>

<template>
  <section aria-labelledby="to-sort-heading" class="flex flex-col gap-8">
    <div class="flex flex-col gap-4">
      <h2 id="to-sort-heading" ref="heading" tabindex="-1" class="title-page">To sort</h2>
      <p>
        Say what each folder or file is. This changes only what ToneSmith shows: the files on the
        server are never moved or changed.
      </p>

      <LoadFailure
        v-if="waiting.loadError.value"
        :message="waiting.loadError.value"
        :busy="retryWaiting.retrying.value"
        @retry="retryWaiting.retry"
      />
      <LoadingMessage v-else-if="!waiting.items.value" text="Loading what waits…" />

      <!-- Always in the page, so that a new number is read out. An empty list has it as its title. -->
      <p
        role="status"
        data-waiting
        :class="waiting.items.value?.length ? 'text-sm text-muted-foreground' : 'sr-only'"
      >
        {{ status() }}
      </p>

      <EmptyState
        v-if="waiting.items.value?.length === 0"
        :level="3"
        title="Nothing to sort"
        :description="
          libraries
            ? 'A folder or file that ToneSmith cannot file by itself waits here, for you to say what it is.'
            : 'An administrator connects folders of the server to your account. What ToneSmith cannot file in them by itself waits here, for you to say what it is.'
        "
      />
      <ul
        v-else-if="waiting.items.value"
        ref="itemList"
        role="list"
        aria-labelledby="to-sort-heading"
        data-items
        class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
      >
        <li
          v-for="(item, index) in waiting.items.value"
          :key="`${item.library_id}/${item.path}`"
          tabindex="-1"
          class="flex min-w-0 flex-col items-start gap-2 rounded-lg border border-border p-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <PathName :id="`${id}-item-${index}`" :path="item.path" />
          <div
            v-if="libraries > 1 || item.shared"
            class="flex max-w-full flex-wrap items-center gap-x-2 gap-y-1"
          >
            <p v-if="libraries > 1" class="text-sm wrap-anywhere text-muted-foreground">
              Library {{ item.library }}
            </p>
            <SharedBadge v-if="item.shared" />
          </div>
          <p>{{ contentsOf(item) }}</p>
          <p v-if="namesOf(item)" class="text-sm wrap-anywhere text-muted-foreground">
            {{ namesOf(item) }}
          </p>
          <button
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            :aria-describedby="`${id}-item-${index}`"
            @click="sort(item)"
          >
            Sort
          </button>
        </li>
      </ul>
      <p
        v-if="waiting.moreError.value"
        role="alert"
        :class="alertVariants({ variant: 'destructive' })"
      >
        {{ waiting.moreError.value }}
      </p>
      <div v-if="waiting.cursor.value">
        <button
          ref="moreItems"
          v-unavailable="waiting.loadingMore.value"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="
            waiting.showMore(
              () => moreItems,
              () => itemList,
              () => heading,
            )
          "
        >
          Show more
        </button>
      </div>
    </div>

    <LoadFailure
      v-if="decided.loadError.value"
      :message="decided.loadError.value"
      :busy="retryDecided.retrying.value"
      @retry="retryDecided.retry"
    />
    <section
      v-if="decided.items.value?.length"
      :aria-labelledby="`${id}-decided`"
      class="flex flex-col gap-3"
    >
      <h3 :id="`${id}-decided`" ref="decidedHeading" tabindex="-1" class="title-section">
        What was decided
      </h3>
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <ul
        ref="decidedList"
        role="list"
        :aria-labelledby="`${id}-decided`"
        data-decisions
        class="rounded-lg border border-border"
      >
        <li
          v-for="(placement, index) in decided.items.value"
          :key="`${placement.library_id}/${placement.path}`"
          tabindex="-1"
          class="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-border p-4 last:border-b-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        >
          <div class="flex min-w-0 flex-1 basis-48 flex-col">
            <PathName :id="`${id}-decision-${index}`" :path="placement.path" />
            <div
              v-if="libraries > 1 || placement.shared"
              class="flex max-w-full flex-wrap items-center gap-x-2 gap-y-1"
            >
              <p v-if="libraries > 1" class="text-sm wrap-anywhere text-muted-foreground">
                Library {{ placement.library }}
              </p>
              <SharedBadge v-if="placement.shared" />
            </div>
            <p class="flex flex-wrap items-center gap-x-1 wrap-anywhere">
              {{ becameOf(placement) }}
              <RouterLink
                v-if="placement.entry"
                :to="{ name: 'library-entry', params: { id: placement.entry.id } }"
                :class="[linkClass, 'min-w-0']"
                >{{ placement.entry.title }}</RouterLink
              >
            </p>
            <p v-if="placement.automatic" class="text-sm text-muted-foreground">
              Joined by itself, as title and author are equal
            </p>
          </div>
          <button
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            :aria-describedby="`${id}-decision-${index}`"
            @click="takeBack(placement, $event)"
          >
            Undo
          </button>
        </li>
      </ul>
      <p
        v-if="decided.moreError.value"
        role="alert"
        :class="alertVariants({ variant: 'destructive' })"
      >
        {{ decided.moreError.value }}
      </p>
      <div v-if="decided.cursor.value">
        <button
          ref="moreDecisions"
          v-unavailable="decided.loadingMore.value"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="
            decided.showMore(
              () => moreDecisions,
              () => decidedList,
              () => decidedHeading,
            )
          "
        >
          Show more
        </button>
      </div>
    </section>

    <SortDialog v-model:open="sorting" :place="place" :reload="reload" />
    <LossDialog v-model:open="asking" @confirm="goOn" />
  </section>
</template>
