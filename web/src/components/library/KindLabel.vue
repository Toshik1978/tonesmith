<script setup lang="ts">
import { kindLabels } from './kinds'

// KindLabel is the name of a kind of material in its colour.
defineProps<{ kind: keyof typeof kindLabels }>()
</script>

<template>
  <span
    data-kind
    class="inline-flex rounded-md px-2 py-0.5 text-sm font-semibold"
    :class="kindLabels[kind].fill"
    >{{ kindLabels[kind].name }}</span
  >
</template>
