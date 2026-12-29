<script setup lang="ts">
import EmptyState from '../components/EmptyState.vue'
</script>

<template>
  <EmptyState
    title="No songs yet"
    description="Your songs will appear here, each with its tabs, lessons and rigs."
  >
    <template #icon><img src="/icon.svg" alt="" width="64" height="64" /></template>
  </EmptyState>
</template>
