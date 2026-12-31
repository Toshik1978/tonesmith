<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import EmptyState from '../components/EmptyState.vue'
import FolderStanding from '../components/library/FolderStanding.vue'
import SharedBadge from '../components/library/SharedBadge.vue'
import SortDialog from '../components/library/SortDialog.vue'
import {
  contentsOf,
  folderAddress,
  nameOf,
  placeOf,
  type Place,
  type Standing,
} from '../components/library/sorting'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import ShowMore from '../components/ShowMore.vue'
import { buttonVariants } from '../components/ui/button'
import { linkClass } from '../components/ui/link'
import { rowClass } from '../components/ui/row'
import { focusAfterAction } from '../composables/focusAfterAction'
import { pagedList } from '../composables/pagedList'
import { ask, type PageAnswer } from '../composables/pageRequest'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useUnsorted } from '../composables/useUnsorted'

defineOptions({ name: 'LibraryFolderPage' })

// The folder is in the address (router.ts), so that Back and a reload work: library is the ID of its library, and path
// is relative to the folder of that. Each is empty when the address has none.
const props = defineProps<{ library: string; path: string }>()

type Page = components['schemas']['LibraryFolderPage']

const api = useApi()
const sessionEnded = useSessionEnded()
const unsorted = useUnsorted()

const id = useId()
const heading = ref<HTMLElement | null>(null)
const itemList = ref<HTMLElement | null>(null)

const name = computed(() => nameOf(props.path) || 'Folder')
// The folders above, from the top.
const above = computed(() => {
  const parts = props.path.split('/').slice(0, -1)

  return parts.map((part, index) => ({ name: part, path: parts.slice(0, index + 1).join('/') }))
})

// answered is the last answer: the library, and what the folder itself counts as.
const answered = shallowRef<Page | null>(null)
const self = computed<Standing | null>(
  () => answered.value && { ...answered.value, path: props.path, is_folder: true, files: noFiles },
)
// The numbers of the folder itself are not told.
const noFiles = { tab: 0, track: 0, video: 0, document: 0, ebook: 0, other: 0 }

// refusal is why there is nothing to show, which no other try can help.
const refusal = shallowRef<{ title: string; description: string } | null>(null)
const notFound = {
  title: 'Folder not found',
  description:
    'There is no such folder in a library that you sort. It may have been renamed or removed.',
}

// refusalOf returns what an answer refuses for good, or null for a failure.
function refusalOf({ error, response }: PageAnswer<unknown>) {
  switch (response?.status) {
    case 400:
    case 404:
      return notFound
    case 403:
    case 409:
      return { title: 'You cannot sort this folder', description: error?.detail ?? '' }
    default:
      return null
  }
}

const refused = (reason: typeof notFound) => ({
  items: [],
  cursor: '',
  commit() {
    refusal.value = reason
  },
})

const list = pagedList<Standing>(
  async (cursor) => {
    const { library: library_id, path } = props
    if (!library_id || !path) {
      return refused(notFound)
    }
    const answer = await ask(() =>
      api.GET('/api/v1/library/folder', { params: { query: { library_id, path, cursor } } }),
    )
    if (answer.response?.status === 401) {
      await sessionEnded()
    }
    const { data } = answer
    if (!data) {
      const reason = refusalOf(answer)

      return reason && refused(reason)
    }

    return {
      items: data.items,
      cursor: data.next_cursor ?? '',
      commit() {
        refusal.value = null
        answered.value = data
      },
    }
  },
  {
    load: 'The folder could not be loaded.',
    more: 'The next folders and files could not be loaded. Try again.',
  },
)
onMounted(list.load)

const { retrying, retry } = useRetryLoad(list.load, () => heading.value)

const number = new Intl.NumberFormat()

// status says how much is listed, for the page and for a screen reader.
const status = computed(() => {
  const count = list.items.value?.length ?? 0
  if (refusal.value || count === 0) {
    return ''
  }
  if (list.cursor.value) {
    return `The first ${number.format(count)} folders and files are listed.`
  }

  return count === 1 ? '1 folder or file.' : `${number.format(count)} folders and files.`
})

// The part, or the folder itself, in the dialog, and the button that opened it.
const place = ref<Place | null>(null)
const sorting = ref(false)
let opener: HTMLElement | null = null

function sort(item: Standing, event: Event) {
  opener = event.currentTarget as HTMLElement
  place.value = placeOf({ ...item, library_id: props.library, shared: answered.value!.shared })
  sorting.value = true
}

// reload shows what a decision made. The dialog gave the focus back to its button, which stays; it goes on to
// the heading, from where the whole list is read anew.
async function reload() {
  void unsorted.refresh(api)
  await list.load()
  opener?.blur()
  await focusAfterAction(() => heading.value)
}

// Another folder is another page: nothing of the one before stays.
watch(
  () => [props.library, props.path],
  async () => {
    sorting.value = false
    refusal.value = null
    list.clear()
    const loaded = list.load()
    await focusAfterAction(() => heading.value)
    await loaded
  },
)
</script>

<template>
  <section aria-labelledby="folder-heading" class="flex flex-col gap-4">
    <nav aria-label="Folders above">
      <ol role="list" class="flex flex-wrap items-center gap-x-2">
        <li>
          <RouterLink :to="{ name: 'to-sort' }" :class="linkClass">To sort</RouterLink>
        </li>
        <li v-for="one in above" :key="one.path" class="flex min-w-0 items-center gap-x-2">
          <span aria-hidden="true">/</span>
          <RouterLink :to="folderAddress(library, one.path)" :class="[linkClass, 'min-w-0']"
            ><bdi class="min-w-0 wrap-anywhere">{{ one.name }}</bdi></RouterLink
          >
        </li>
      </ol>
    </nav>
    <h2 id="folder-heading" ref="heading" tabindex="-1" class="title-page wrap-anywhere">
      <bdi>{{ name }}</bdi>
    </h2>

    <LoadFailure
      v-if="list.loadError.value"
      :message="list.loadError.value"
      :busy="retrying"
      @retry="retry"
    />
    <LoadingMessage v-else-if="!list.items.value" text="Loading the folder…" />

    <EmptyState
      v-if="refusal"
      :level="3"
      :title="refusal.title"
      :description="refusal.description"
    />
    <template v-else-if="list.items.value && answered && self">
      <div class="flex max-w-full flex-wrap items-center gap-x-2 gap-y-1">
        <p data-library class="text-sm wrap-anywhere text-muted-foreground">
          Library <bdi>{{ answered.library }}</bdi>
        </p>
        <SharedBadge v-if="answered.shared" />
      </div>
      <div
        v-if="self.counts_as || self.in_parts || list.items.value.length > 0"
        class="flex flex-wrap items-center gap-x-4 gap-y-2"
      >
        <p v-if="self.counts_as || self.in_parts" data-self class="min-w-0 wrap-anywhere">
          <FolderStanding :item="self" />
        </p>
        <button
          v-if="list.items.value.length > 0"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          aria-describedby="folder-heading"
          @click="sort(self, $event)"
        >
          Sort
        </button>
      </div>
      <p>
        You can sort the whole folder, or each folder or file in it by itself. This changes only
        what ToneSmith shows, and you can undo it on the page To sort.
      </p>
      <div>
        <RouterLink :to="{ name: 'to-sort', hash: '#decided' }" :class="linkClass"
          >What was decided</RouterLink
        >
      </div>
    </template>

    <!-- Always in the page, so that a new number is read out. -->
    <p role="status" data-listed :class="status ? 'text-sm text-muted-foreground' : 'sr-only'">
      {{ status }}
    </p>

    <template v-if="!refusal">
      <EmptyState
        v-if="list.items.value?.length === 0"
        :level="3"
        title="Nothing in this folder"
        description="All files that were in it are missing. They are listed here again once they are back."
      />
      <ul
        v-else-if="list.items.value"
        ref="itemList"
        role="list"
        aria-labelledby="folder-heading"
        data-items
        class="rounded-lg border border-border"
      >
        <li
          v-for="(item, index) in list.items.value"
          :key="item.path"
          tabindex="-1"
          :class="[rowClass, 'flex flex-wrap items-center gap-x-4 gap-y-2']"
        >
          <div class="flex min-w-0 flex-1 basis-48 flex-col gap-1">
            <span class="font-semibold wrap-anywhere"
              ><bdi :id="`${id}-item-${index}`" data-name>{{ nameOf(item.path) }}</bdi></span
            >
            <p class="text-sm text-muted-foreground">{{ contentsOf(item.files) }}</p>
            <p class="wrap-anywhere">
              <FolderStanding :item="item" />
            </p>
          </div>
          <div class="flex flex-wrap gap-2">
            <button
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="`${id}-item-${index}`"
              @click="sort(item, $event)"
            >
              Sort
            </button>
            <RouterLink
              v-if="item.is_folder"
              :to="folderAddress(library, item.path)"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="`${id}-item-${index}`"
              >Open</RouterLink
            >
          </div>
        </li>
      </ul>
      <ShowMore
        :more="list.cursor.value !== ''"
        :busy="list.loadingMore.value"
        :error="list.moreError.value"
        @show="
          (button) =>
            list.showMore(
              () => button,
              () => itemList,
              () => heading,
            )
        "
      />
    </template>

    <SortDialog v-model:open="sorting" :place="place" :reload="reload" />
  </section>
</template>
