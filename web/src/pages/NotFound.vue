<script setup lang="ts">
import { RouterLink } from 'vue-router'

import EmptyState from '../components/EmptyState.vue'
</script>

<template>
  <EmptyState title="Page not found" description="There is no page at this address.">
    <template #action
      ><RouterLink to="/" class="btn min-h-11">Go to the start page</RouterLink></template
    >
  </EmptyState>
</template>
