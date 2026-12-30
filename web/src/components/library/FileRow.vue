<script setup lang="ts">
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { useFilePlayer } from '../../composables/useFilePlayer'
import FileControls from './FileControls.vue'

// FileRow is one file of an entry in a list of them: its name, which plays, opens or downloads it unless it is missing,
// what it says about itself, and its size. It says when the file is in the player, and of one that is missing since when
// and where it was last.
const {
  file,
  folder,
  place = '',
} = defineProps<{
  file: components['schemas']['LibraryEntryFile']
  // folder is that of the file in its library; empty for the top one.
  folder: string
  // place says where the file is, in a list of files from several folders.
  place?: string
}>()

const { playing } = useFilePlayer()
const current = computed(() => playing.value?.id === file.id)

// sizeOf writes a size as people read it, in steps of 1000 as the names of the units mean.
function sizeOf(bytes: number) {
  const units = ['byte', 'kilobyte', 'megabyte', 'gigabyte']
  const step = Math.min(Math.floor(Math.log10(Math.max(bytes, 1)) / 3), units.length - 1)

  return new Intl.NumberFormat(undefined, {
    style: 'unit',
    unit: units[step],
    unitDisplay: step === 0 ? 'long' : 'short',
    maximumFractionDigits: bytes / 1000 ** step < 10 ? 1 : 0,
  }).format(bytes / 1000 ** step)
}

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

const facts = computed(() => {
  const { name, title, tuning, size } = file
  // A name such as "01 First steps.mp3" says the title already.
  const saysMore = title && !name.toLowerCase().includes(title.toLowerCase())

  return [place, saysMore && `Title: ${title}`, tuning && `Tuning: ${tuning}`, sizeOf(size)]
    .filter(Boolean)
    .join(' · ')
})
</script>

<template>
  <li
    :class="[
      'flex flex-col border-b border-border px-4 py-1 last:border-b-0',
      current && 'bg-accent',
    ]"
  >
    <p v-if="file.missing" data-file-name class="ps-6 pt-1 wrap-anywhere">{{ file.name }}</p>
    <FileControls v-else :file="file" />
    <!-- Below the name, which stands beside its sign. -->
    <p class="ps-6 pb-1 text-sm wrap-anywhere text-muted-foreground">
      <template v-if="file.missing_since"
        ><span class="text-warning">Missing</span> since
        <time :datetime="file.missing_since">{{
          dateTime.format(new Date(file.missing_since))
        }}</time>
        · Last at {{ [folder, file.name].filter(Boolean).join('/') }} ·
      </template>
      <template v-if="current"
        ><span class="font-semibold text-foreground">In the player</span> · </template
      >{{ facts }}
    </p>
  </li>
</template>
