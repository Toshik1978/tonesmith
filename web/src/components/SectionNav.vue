<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../api/client'
import { useSections } from '../composables/useSections'
import { useSession } from '../composables/useSession'
import { useUnsorted } from '../composables/useUnsorted'
import { badgeVariants } from './ui/badge'

// SectionNav is the navigation of the app's sections (composables/useSections.ts). It is one list in one place of the
// document, which a wide window shows in the row of the top bar and CSS fixes to the bottom of a narrow one.
// data-bottom-bar tells style.css that the bar is there, which gives its height to --bottom-bar.
//
// To sort has the number of what waits beside it. In the bar it is laid over the free place beside the icon, so that
// nothing moves when it comes, with less room at its sides, so that 1,234 fits; in the top bar the section is the last one, and there is room after it.
const api = useApi()
const session = useSession()
const sections = useSections()
const unsorted = useUnsorted()

const isToSort = ({ name }: { name: unknown }) => name === 'to-sort'

// Asked for once for each user, as long as the section is listed.
watch(
  () => sections.value.some(isToSort) && session.user.value?.id,
  (user) => {
    unsorted.set(0)
    if (user) {
      void unsorted.refresh(api)
    }
  },
  { immediate: true },
)

const number = new Intl.NumberFormat()
const waiting = computed(() => unsorted.total.value && number.format(unsorted.total.value))
</script>

<template>
  <nav
    v-if="sections.length"
    aria-label="Main"
    data-bottom-bar
    class="max-md:fixed max-md:inset-x-0 max-md:bottom-0 max-md:z-10 max-md:h-(--bottom-bar) max-md:border-t max-md:border-border max-md:bg-background max-md:pb-(--safe-bottom)"
  >
    <!-- Below md no gap and no side padding: with text at 200 % the names need the whole width. -->
    <ul class="flex max-md:h-full md:gap-1">
      <li v-for="section in sections" :key="String(section.name)" class="max-md:flex-1">
        <!-- At the edges of the window the outline is drawn inside the link, so that it is not cut off. -->
        <RouterLink
          :to="{ name: section.name }"
          :aria-current="section.current ? 'page' : undefined"
          :class="[
            'flex min-h-11 min-w-[44px] items-center justify-center gap-1 rounded-md text-sm whitespace-nowrap max-md:relative max-md:h-full max-md:flex-col max-md:short:flex-row md:px-3',
            'focus-visible:outline-2 focus-visible:outline-ring max-md:focus-visible:-outline-offset-2 md:focus-visible:outline-offset-2',
            section.current ? 'bg-accent font-semibold text-accent-foreground' : 'hover:bg-muted',
          ]"
        >
          <component :is="section.icon" class="size-5 shrink-0" />
          <!-- What a screen reader hears is one text of its own: between two parts it would put a space before the comma. -->
          <span v-if="isToSort(section) && waiting" class="sr-only"
            >{{ section.label }}, {{ waiting }} waiting</span
          >
          <span
            data-label
            :class="section.current && 'underline decoration-2 underline-offset-4'"
            :aria-hidden="isToSort(section) && waiting ? 'true' : undefined"
            >{{ section.label }}</span
          >
          <span
            v-if="isToSort(section) && waiting"
            data-count
            aria-hidden="true"
            :class="[
              badgeVariants({ variant: section.current ? 'plain' : 'accent' }),
              'max-md:absolute max-md:px-1 max-md:top-1 max-md:left-1/2 max-md:ms-3 max-md:short:right-1 max-md:short:left-auto max-md:short:ms-0',
            ]"
            >{{ waiting }}</span
          >
        </RouterLink>
      </li>
    </ul>
  </nav>
</template>
