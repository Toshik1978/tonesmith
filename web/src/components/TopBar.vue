<script setup lang="ts">
import { onMounted, ref, useId, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'

import { useApi } from '../api/client'
import { useMenu } from '../composables/useMenu'
import ThemePicker from './ThemePicker.vue'

const api = useApi()
const route = useRoute()

const menuId = useId()
const area = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const { open, listeners } = useMenu(area, button)

// Going to another page closes the menu.
watch(
  () => route.fullPath,
  () => {
    open.value = false
  },
)

// version is the version of the running service. It is a courtesy: when it cannot be fetched the menu
// simply leaves it out.
const version = ref('')

onMounted(async () => {
  try {
    const { data } = await api.GET('/api/v1/version')
    version.value = data?.version ?? ''
  } catch {
    // The server is unreachable; the version stays out of the menu.
  }
})

const focusRing =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary'
</script>

<template>
  <header class="border-b border-base-300 bg-base-100">
    <div class="mx-auto flex max-w-[96rem] items-center gap-2 px-4 py-2">
      <h1 class="shrink-0 text-lg font-semibold">
        <RouterLink
          to="/"
          class="flex min-h-11 items-center gap-2 rounded-field px-1"
          :class="focusRing"
        >
          <img src="/icon.svg" alt="" width="24" height="24" />
          ToneSmith
        </RouterLink>
      </h1>

      <div ref="area" class="relative ml-auto" v-on="listeners">
        <button
          ref="button"
          type="button"
          class="btn btn-ghost min-h-11"
          :aria-expanded="open"
          :aria-controls="menuId"
          @click="open = !open"
        >
          Menu
        </button>
        <div
          v-if="open"
          :id="menuId"
          data-menu
          class="absolute top-full right-0 z-20 mt-2 flex w-72 max-w-[calc(100vw-2rem)] flex-col gap-3 rounded-box border border-base-300 bg-base-100 p-4"
        >
          <ThemePicker />
          <p v-if="version" class="text-xs">Version {{ version }}</p>
        </div>
      </div>
    </div>
  </header>
</template>
