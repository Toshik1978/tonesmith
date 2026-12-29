<script setup lang="ts">
import { useId } from 'vue'

import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { useToasts } from '../../composables/useToasts'

// A page for the end-to-end tests of the navigation (web/e2e/components.spec.ts) with four sections, while the app has
// only one: the bar, a long page with a field at its end, and a toast. It exists only under the Vite development server
// (see the dev routes in router.ts), is not part of the built application and goes when the second section is built.
const toasts = useToasts()
const fieldId = useId()
</script>

<template>
  <section class="flex flex-col items-start gap-4">
    <h2 class="title-section">Navigation harness</h2>
    <button
      type="button"
      :class="buttonVariants({ variant: 'outline' })"
      @click="toasts.info('Page toast', { timeoutMs: 0 })"
    >
      Show toast
    </button>
    <p v-for="line in 40" :key="line">Line {{ line }} of a long page.</p>
    <label :for="fieldId">Last field</label>
    <input :id="fieldId" :class="inputClass" />
  </section>
</template>
