<script setup lang="ts">
import { computed } from 'vue'

import type { components } from '../../api/schema'

// FileRow is one file of an entry in a list of them: its name, what it says about itself, and its size.
const { file, place = '' } = defineProps<{
  file: components['schemas']['LibraryEntryFile']
  // place says where the file is, in a list of files from several folders.
  place?: string
}>()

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
  <li class="flex flex-col border-b border-border px-4 py-2 last:border-b-0">
    <p data-file-name class="wrap-anywhere">{{ file.name }}</p>
    <p class="text-sm wrap-anywhere text-muted-foreground">
      <template v-if="file.missing"><span class="text-warning">Missing</span> · </template
      >{{ facts }}
    </p>
  </li>
</template>
