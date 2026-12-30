<script setup lang="ts">
import { ChevronRight } from '@lucide/vue'
import { computed, useId } from 'vue'

import type { components } from '../../api/schema'
import FileRow from './FileRow.vue'

// EntryFiles shows the files of an entry by folder. Those that are in no folder stand above; the folders open one at a
// time, so that one with hundreds of files does not push the others away. The browser does that for details elements
// with one name.
const { folders } = defineProps<{
  folders: components['schemas']['LibraryEntryFolder'][]
  // libraries says to name the library of each folder.
  libraries: boolean
  // labelledby is the id of the title above.
  labelledby: string
}>()

const group = useId()
const loose = computed(() => folders.filter(({ path }) => !path))
const named = computed(() => folders.filter(({ path }) => path))

// keepInSight brings the folder that was just opened back into the window: the long one above it, which closed, has
// pulled the page away under it. The only folder is open from the start, and the page does not go to it.
function keepInSight(event: Event) {
  const folder = event.currentTarget as HTMLDetailsElement
  if (folder.open && named.value.length > 1) {
    folder.querySelector('summary')!.scrollIntoView({ block: 'nearest' })
  }
}

const number = new Intl.NumberFormat()
const countOf = (files: unknown[]) =>
  `${number.format(files.length)} ${files.length === 1 ? 'file' : 'files'}`
</script>

<template>
  <!-- Two libraries can have one name, so a folder has no key but its place. -->
  <div v-for="(folder, index) in loose" :key="index" class="flex flex-col gap-1">
    <p v-if="libraries" class="text-sm wrap-anywhere text-muted-foreground">
      Library {{ folder.library }}
    </p>
    <ul role="list" :aria-labelledby="labelledby" class="rounded-lg border border-border">
      <FileRow
        v-for="file in folder.files"
        :key="file.id"
        :file="file"
        :folder="folder.path_in_library"
      />
    </ul>
  </div>

  <div v-if="named.length" class="rounded-lg border border-border">
    <details
      v-for="(folder, index) in named"
      :key="index"
      :name="group"
      :open="named.length === 1"
      class="group border-b border-border last:border-b-0"
      @toggle="keepInSight"
    >
      <summary
        class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg px-4 py-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden"
      >
        <ChevronRight class="size-5 shrink-0 group-open:rotate-90" />
        <span class="flex min-w-0 flex-1 flex-col">
          <span :id="`${group}-${index}`" class="font-semibold wrap-anywhere">{{
            folder.path
          }}</span>
          <span v-if="libraries" class="text-sm wrap-anywhere text-muted-foreground"
            >Library {{ folder.library }}</span
          >
        </span>
        <span class="shrink-0 text-sm text-muted-foreground">{{ countOf(folder.files) }}</span>
      </summary>
      <ul role="list" :aria-labelledby="`${group}-${index}`" class="border-t border-border">
        <FileRow
          v-for="file in folder.files"
          :key="file.id"
          :file="file"
          :folder="folder.path_in_library"
        />
      </ul>
    </details>
  </div>
</template>
