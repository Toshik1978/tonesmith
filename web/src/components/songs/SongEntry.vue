<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'

import type { components } from '../../api/schema'
import { useFilePlayer } from '../../composables/useFilePlayer'
import { vUnavailable } from '../../directives/unavailable'
import FileControls from '../library/FileControls.vue'
import type { EntryKind } from '../library/kinds'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { blockLinkClass } from '../ui/link'
import { nameOfEntry } from './entries'
import SongBlock from './SongBlock.vue'

// SongEntry is an entry of the Library that a song has. One that is a single file is played, opened or downloaded here.
// Any other leads to its page in the Library: a book, a course, one whose file is missing and one whose file is there
// more than once. The page changes its note or detaches it when its buttons ask for it.
const { entry } = defineProps<{
  entry: components['schemas']['SongEntry']
  // busy says that something of the song is being changed, and failure why this entry was not detached.
  busy: boolean
  failure: string
}>()

const emit = defineEmits<{ note: []; detach: [button: HTMLElement] }>()

const { playing } = useFilePlayer()
const current = computed(() => playing.value !== null && playing.value.id === entry.single_file?.id)

// Only a file without an entry can be of the kind other.
const kind = computed(() => entry.kind as EntryKind)

const name = computed(() => nameOfEntry(entry))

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
        ><span class="min-w-0 wrap-anywhere">{{ name }}</span></RouterLink
      >
    </div>
    <p v-if="!entry.file_name && entry.person" class="wrap-anywhere">{{ entry.person }}</p>
    <p v-if="entry.tuning" class="text-sm wrap-anywhere">Tuning: {{ entry.tuning }}</p>
    <p v-if="entry.note" class="text-sm wrap-anywhere">Note: {{ entry.note }}</p>
    <p v-if="current" class="text-sm font-semibold">In the player</p>
    <template #status>
      <p
        v-if="status"
        data-status
        :class="alertVariants({ variant: entry.missing ? 'warning' : 'info' })"
      >
        {{ status }}
      </p>
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <div class="flex flex-wrap gap-2">
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-label="entry.note ? `Change note of ${name}` : `Add a note to ${name}`"
          @click="emit('note')"
        >
          {{ entry.note ? 'Change note' : 'Add a note' }}
        </button>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-label="`Detach ${name}`"
          @click="emit('detach', $event.currentTarget as HTMLElement)"
        >
          Detach
        </button>
      </div>
    </template>
  </SongBlock>
</template>
