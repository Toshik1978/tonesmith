<script setup lang="ts">
import { ref, useId } from 'vue'

import ConfirmDialog from '../../components/ConfirmDialog.vue'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { useToasts } from '../../composables/useToasts'

// A page for the end-to-end tests of ConfirmDialog, ToastHost and what the bar of the sections could cover
// (web/e2e/components.spec.ts) in a real browser: it is long and has a field at its end. It exists
// only under the Vite development server (see the dev route in router.ts) and is not part of the built application.
const open = ref(false)
const toasts = useToasts()
const fieldId = useId()
</script>

<template>
  <section class="flex flex-col gap-4">
    <h2 class="title-section">Dialog harness</h2>
    <div class="flex gap-2">
      <button type="button" :class="buttonVariants({ variant: 'outline' })" @click="open = true">
        Open dialog
      </button>
      <button
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        @click="toasts.info('Page toast')"
      >
        Show page toast
      </button>
    </div>

    <ConfirmDialog v-model:open="open" title="Delete note" confirm="Delete">
      <label class="flex flex-col gap-1">
        Note
        <input :class="inputClass" />
      </label>
      <div class="mt-4 flex gap-2">
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="toasts.success('Saved')"
        >
          Save
        </button>
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="toasts.error('Could not save')"
        >
          Fail
        </button>
      </div>
      <p class="mt-4">The note is lost.</p>
    </ConfirmDialog>

    <p v-for="line in 40" :key="line">Line {{ line }} of a long page.</p>
    <label :for="fieldId">Last field</label>
    <input :id="fieldId" :class="inputClass" />
  </section>
</template>
