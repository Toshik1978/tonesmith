<script setup lang="ts">
// EmptyState tells the user what will appear in a place that has nothing in it yet: a title, a description, and
// optionally an icon and an action (such as a button that creates the first item).
// level is the level of the title's heading: 2 unless the state sits under a heading of its own, which it follows by one.
const { level = 2 } = defineProps<{
  title: string
  description: string
  level?: 2 | 3 | 4
}>()
</script>

<template>
  <section class="mx-auto flex max-w-md flex-col items-center gap-3 px-4 py-12 text-center">
    <div v-if="$slots.icon" data-empty-icon aria-hidden="true" class="text-4xl">
      <slot name="icon" />
    </div>
    <component :is="`h${level}`" class="text-lg font-semibold">{{ title }}</component>
    <p>{{ description }}</p>
    <div v-if="$slots.action" data-empty-action class="mt-2">
      <slot name="action" />
    </div>
  </section>
</template>
