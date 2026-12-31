<script setup lang="ts">
import { RouterLink } from 'vue-router'

import type { components } from '../../api/schema'
import KindLabel from '../library/KindLabel.vue'
import { linkClass } from '../ui/link'
import { rowClass } from '../ui/row'

// SongRow is one song in a list of them: its title, which leads to its page, its artist, as two songs can have one
// title, and the kinds of what the user has for it, where that is known. The row can take the focus, for when the button below the list goes.
defineProps<{
  song: components['schemas']['SongName'] & Partial<components['schemas']['SongSummary']>
}>()
</script>

<template>
  <li
    tabindex="-1"
    data-song
    :class="[rowClass, 'grid gap-2 sm:grid-cols-2 sm:items-center sm:gap-4']"
  >
    <div class="flex min-w-0 flex-col">
      <p data-title class="font-semibold wrap-anywhere">
        <RouterLink :to="{ name: 'song', params: { id: song.id } }" :class="linkClass">{{
          song.title
        }}</RouterLink>
      </p>
      <p v-if="song.artist" class="wrap-anywhere">{{ song.artist }}</p>
      <p v-else class="text-muted-foreground">No artist</p>
    </div>
    <ul v-if="song.has?.length" role="list" aria-label="What it has" class="flex flex-wrap gap-1">
      <li v-for="kind in song.has" :key="kind" class="flex"><KindLabel :kind="kind" /></li>
    </ul>
  </li>
</template>
