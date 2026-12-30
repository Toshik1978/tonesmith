<script setup lang="ts">
import { ref } from 'vue'

// BookCover shows the cover of the book with this id once it has loaded. Its room is there from the start, so that
// nothing moves then, and stays empty for a book without a cover: only loading it tells. The title next to it says what
// the book is, so the image has no text of its own.
defineProps<{ id: string }>()

const shown = ref(false)
</script>

<template>
  <div data-cover class="h-28 w-20 shrink-0 sm:h-36 sm:w-24">
    <img
      :src="`/api/v1/library/entries/${id}/cover`"
      alt=""
      :class="['size-full object-contain object-top', { invisible: !shown }]"
      @load="shown = true"
    />
  </div>
</template>
