<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'

import { useSections } from '../composables/useSections'

// SectionNav is the navigation of the app's sections (composables/useSections.ts). It is one list in one place of the
// document, which a wide window shows in the row of the top bar and CSS fixes to the bottom of a narrow one. There a
// bar with one section would lead nowhere, so it is not shown. data-bottom-bar tells style.css that the bar is there,
// which gives its height to --bottom-bar.
const sections = useSections()
const bar = computed(() => sections.value.length > 1)
</script>

<template>
  <nav
    v-if="sections.length"
    aria-label="Main"
    :data-bottom-bar="bar ? '' : undefined"
    :class="
      bar
        ? 'max-md:fixed max-md:inset-x-0 max-md:bottom-0 max-md:z-10 max-md:h-(--bottom-bar) max-md:border-t max-md:border-border max-md:bg-background max-md:pb-(--safe-bottom)'
        : 'max-md:hidden'
    "
  >
    <!-- Below md no gap and no side padding: with text at 200 % the names need the whole width. -->
    <ul class="flex max-md:h-full md:gap-1">
      <li v-for="section in sections" :key="String(section.name)" class="max-md:flex-1">
        <!-- At the edges of the window the outline is drawn inside the link, so that it is not cut off. -->
        <RouterLink
          :to="{ name: section.name }"
          :aria-current="section.current ? 'page' : undefined"
          :class="[
            'flex min-h-11 min-w-[44px] items-center justify-center gap-1 rounded-md text-sm whitespace-nowrap max-md:h-full max-md:flex-col max-md:short:flex-row md:px-3',
            'focus-visible:outline-2 focus-visible:outline-ring max-md:focus-visible:-outline-offset-2 md:focus-visible:outline-offset-2',
            section.current
              ? 'bg-accent font-semibold text-accent-foreground underline decoration-2 underline-offset-4'
              : 'hover:bg-muted',
          ]"
        >
          <component :is="section.icon" class="size-5 shrink-0" />
          {{ section.label }}
        </RouterLink>
      </li>
    </ul>
  </nav>
</template>
