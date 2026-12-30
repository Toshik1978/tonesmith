<script setup lang="ts">
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { alertVariants } from '../ui/alert'

// MissingFiles says of an entry whose files are all missing that they were not found, since when none is there, and where
// they were, by folder. The slot holds what can be done about it.
const { folders, libraries } = defineProps<{
  folders: components['schemas']['LibraryEntryFolder'][]
  // libraries says to name the library of each folder.
  libraries: boolean
}>()

const files = computed(() => folders.flatMap((folder) => folder.files))
const single = computed(() => files.value.length === 1)

// The last file that went decides. The server writes all times alike, in UTC, but with fractions only where there are.
const since = computed(
  () => new Date(Math.max(...files.value.map((file) => Date.parse(file.missing_since!)))),
)

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const number = new Intl.NumberFormat()

const places = computed(() =>
  folders.map(({ library, path_in_library: path, files: inFolder }) => {
    const place =
      inFolder.length === 1
        ? [path, inFolder[0]!.name].filter(Boolean).join('/')
        : `${path || 'The top folder'}, ${number.format(inFolder.length)} files`

    return libraries ? `${place} in the library ${library}` : place
  }),
)
</script>

<template>
  <div data-missing :class="alertVariants({ variant: 'warning' })">
    <div class="flex min-w-0 flex-col items-start gap-2">
      <p class="font-semibold">
        {{
          single
            ? 'Its file was not found at the last good reading.'
            : 'None of its files was found at the last good reading.'
        }}
      </p>
      <p>
        Missing since
        <time :datetime="since.toISOString()">{{ dateTime.format(since) }}</time>. The entry comes
        back by itself when {{ single ? 'the file does' : 'the files do' }}.
      </p>
      <p>{{ places.length === 1 ? 'Last place:' : 'Last places:' }}</p>
      <ul class="list-disc ps-6">
        <li v-for="(place, index) in places" :key="index">{{ place }}</li>
      </ul>
      <slot />
    </div>
  </div>
</template>
