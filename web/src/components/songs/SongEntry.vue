<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'

import type { components } from '../../api/schema'
import { useFilePlayer } from '../../composables/useFilePlayer'
import FileControls from '../library/FileControls.vue'
import type { EntryKind } from '../library/kinds'
import { alertVariants } from '../ui/alert'
import { blockLinkClass } from '../ui/link'
import SongBlock from './SongBlock.vue'

// SongEntry is an entry of the Library that a song has. One that is a single file is played, opened or downloaded here.
// Any other leads to its page in the Library: a book, a course, one whose file is missing and one whose file is there
// more than once.
const { entry } = defineProps<{ entry: components['schemas']['SongEntry'] }>()

const { playing } = useFilePlayer()
const current = computed(() => playing.value !== null && playing.value.id === entry.single_file?.id)

// Only a file without an entry can be of the kind other.
const kind = computed(() => entry.kind as EntryKind)

const status = computed(() => {
  if (entry.missing) {
    return 'Missing: it was not found at the last good reading. Its page in the Library says where it was.'
  }

  return entry.file_name && !entry.single_file
    ? 'This file is there more than once. Its page in the Library lists each of them.'
    : ''
})
</script>

<template>
  <SongBlock :kind="kind">
    <div data-name class="title-sub">
      <FileControls v-if="entry.single_file" :file="entry.single_file" on-block />
      <RouterLink
        v-else
        :to="{ name: 'library-entry', params: { id: entry.entry_id! } }"
        :class="blockLinkClass"
        ><span class="min-w-0 wrap-anywhere">{{ entry.file_name || entry.title }}</span></RouterLink
      >
    </div>
    <p v-if="!entry.file_name && entry.person" class="wrap-anywhere">{{ entry.person }}</p>
    <p v-if="entry.tuning" class="text-sm wrap-anywhere">Tuning: {{ entry.tuning }}</p>
    <p v-if="entry.note" class="text-sm wrap-anywhere">Note: {{ entry.note }}</p>
    <p v-if="current" class="text-sm font-semibold">In the player</p>
    <template v-if="status" #status>
      <p data-status :class="alertVariants({ variant: entry.missing ? 'warning' : 'info' })">
        {{ status }}
      </p>
    </template>
  </SongBlock>
</template>
