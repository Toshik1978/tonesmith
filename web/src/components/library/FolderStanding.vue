<script setup lang="ts">
import { badgeVariants } from '../ui/badge'
import { nameOf, standingOf, type Standing } from './sorting'

// FolderStanding says what a folder or file counts as, by which decision when that is one further up, and whether it is
// sorted in parts. It is text for a paragraph.
defineProps<{ item: Standing }>()
</script>

<template>
  <template v-if="item.counts_as">
    {{ standingOf(item)
    }}<template v-if="item.decided && item.decided !== item.path"
      >, as the folder <bdi>{{ nameOf(item.decided) }}</bdi></template
    >
  </template>
  {{ ' ' }}
  <span v-if="item.in_parts" :class="badgeVariants()">Sorted in parts</span>
</template>
