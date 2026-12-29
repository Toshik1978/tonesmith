<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'

import { useSession } from '../../composables/useSession'

// SettingsLayout is the Settings page: a navigation of its sections and, beside it on large screens and above it on
// phones, the section that is open. The sections are the child routes of this layout that carry a settingsSection label
// in their meta (router.ts), in the order the router lists them, so adding a section is adding such a route. A section
// for administrators is listed to them only, and one of the built-in login only while that is the login.
const route = useRoute()
const session = useSession()

const sections = computed(() => {
  const layout = route.matched.find((record) => record.children.length > 0)

  return (layout?.children ?? [])
    .filter(
      ({ meta }) =>
        meta?.settingsSection &&
        (!meta.admin || session.user.value?.is_admin) &&
        !(meta.builtInLogin && session.isExternal.value),
    )
    .map(({ name, meta }) => ({ name: name!, label: meta!.settingsSection! }))
})
</script>

<template>
  <section aria-labelledby="settings-heading" class="flex flex-col gap-4">
    <h2 id="settings-heading" class="title-page">Settings</h2>
    <div class="flex flex-col gap-4 lg:flex-row lg:items-start">
      <nav aria-label="Settings sections" class="lg:w-56 lg:shrink-0">
        <ul class="flex w-full flex-wrap gap-1 lg:flex-col lg:flex-nowrap">
          <li v-for="section in sections" :key="String(section.name)">
            <RouterLink
              :to="{ name: section.name }"
              exact-active-class="bg-accent text-accent-foreground font-semibold underline decoration-2 underline-offset-4"
              class="flex min-h-11 items-center rounded-md px-3 py-2 not-aria-[current=page]:hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              {{ section.label }}
            </RouterLink>
          </li>
        </ul>
      </nav>
      <div class="min-w-0 flex-1">
        <RouterView />
      </div>
    </div>
  </section>
</template>
