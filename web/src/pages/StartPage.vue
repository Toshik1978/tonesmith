<script setup lang="ts">
import EmptyState from '../components/EmptyState.vue'
</script>

<template>
  <EmptyState
    title="Nothing here yet"
    description="Your tabs, books, backing tracks, rigs and notes will appear here."
  >
    <template #icon><img src="/icon.svg" alt="" width="64" height="64" /></template>
  </EmptyState>
</template>
