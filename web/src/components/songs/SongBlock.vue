<script setup lang="ts">
import type { components } from '../../api/schema'
import { kindLabels } from '../library/kinds'

// SongBlock is the frame of one thing that a song has, an <li>: a block filled with the colour of its kind, with the
// name of the kind above the slot. The slot status takes what is to be said of the thing, or done with it, below the
// block.
defineProps<{ kind: components['schemas']['SongHas'] }>()
</script>

<template>
  <li data-thing class="flex min-w-0 flex-col gap-2">
    <div :data-kind="kind" :class="['flex flex-col gap-1 rounded-lg p-4', kindLabels[kind].fill]">
      <p class="text-sm font-semibold">{{ kindLabels[kind].name }}</p>
      <slot />
    </div>
    <slot name="status" />
  </li>
</template>
