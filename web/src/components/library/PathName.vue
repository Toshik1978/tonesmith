<script setup lang="ts">
import { computed } from 'vue'

import { nameOf } from './sorting'

// PathName is where a folder or a file lies in its library: its name, and before it the way there, less strong.
const { path } = defineProps<{ path: string }>()

const name = computed(() => nameOf(path))
const way = computed(() => path.slice(0, path.length - name.value.length))
</script>

<template>
  <span data-path class="wrap-anywhere"
    ><span v-if="way" class="text-muted-foreground">{{ way }}</span
    ><span class="font-semibold">{{ name }}</span></span
  >
</template>
