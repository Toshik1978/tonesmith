<script setup lang="ts">
import { computed, ref, useId } from 'vue'

import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { useUndo } from '../../composables/useUndo'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import LossDialog from './LossDialog.vue'
import PathName from './PathName.vue'
import SortDialog from './SortDialog.vue'
import type { Place } from './sorting'

type Entry = components['schemas']['LibraryEntry']
type Folder = components['schemas']['LibraryEntryFolder']
type EntryPlace = components['schemas']['LibraryEntryPlace']

// EntryPlaces lists the folders and files that an entry consists of, for who may change it: each can be something else,
// and one that is here by a decision can be separated again.
const {
  entry,
  libraries,
  reload: reloadPage,
} = defineProps<{
  entry: Entry
  // libraries says that the folders are in different libraries, so that each is named.
  libraries: boolean
  // reload has the page load the entry with this id again, if it still shows it. The entry can be gone then.
  reload: (id: string) => Promise<void>
}>()

const id = useId()
const heading = ref<HTMLElement | null>(null)

const places = computed(() =>
  entry.folders.flatMap((folder) => folder.places.map((place) => ({ ...place, folder }))),
)
type Row = EntryPlace & { folder: Folder }

async function reload() {
  await reloadPage(entry.id)
  await focusAfterAction(() => heading.value)
}

const { busy, failure, undo, asking, goOn } = useUndo(reload)

// The place in the dialog.
const sorted = ref<Place | null>(null)
const sorting = ref(false)

function sort({ folder, path, file_kind, makes_entry }: Row) {
  sorted.value = {
    library_id: folder.library_id,
    path,
    file_kind,
    shared: entry.shared,
    entry: { id: entry.id, made: makes_entry ? [entry.kind, entry.read.kind] : [] },
  }
  sorting.value = true
}
</script>

<template>
  <section :aria-labelledby="`${id}-heading`" class="flex flex-col gap-3">
    <h3 :id="`${id}-heading`" ref="heading" tabindex="-1" class="title-section">
      Where it comes from
    </h3>
    <p class="text-sm text-muted-foreground">
      Sorting changes only what ToneSmith shows: the files on the server are never moved or changed.
    </p>
    <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failure }}
    </p>
    <ul role="list" :aria-labelledby="`${id}-heading`" class="rounded-lg border border-border">
      <li
        v-for="(place, index) in places"
        :key="`${place.folder.library_id}/${place.path}`"
        class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border p-4 last:border-b-0"
      >
        <div class="flex min-w-0 flex-1 basis-48 flex-col">
          <PathName :id="`${id}-${index}`" :path="place.path" />
          <p v-if="libraries" class="text-sm wrap-anywhere text-muted-foreground">
            Library {{ place.folder.library }}
          </p>
          <p v-if="place.decision" class="text-sm wrap-anywhere text-muted-foreground">
            {{ place.decision.automatic ? 'Joined by itself' : 'Sorted by hand'
            }}{{
              place.decision.path === place.path ? '' : ` with the folder ${place.decision.path}`
            }}{{ place.decision.automatic ? ', as title and author are equal' : '' }}
          </p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            v-if="place.decision"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            :aria-describedby="`${id}-${index}`"
            @click="undo(place.folder.library_id, place.decision.path)"
          >
            Separate
          </button>
          <button
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            :aria-describedby="`${id}-${index}`"
            @click="sort(place)"
          >
            Sort differently
          </button>
        </div>
      </li>
    </ul>

    <SortDialog v-model:open="sorting" :place="sorted" :reload="reload" />
    <LossDialog v-model:open="asking" @confirm="goOn" />
  </section>
</template>
