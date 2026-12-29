<script setup lang="ts">
import { computed } from 'vue'

import { useSession } from '../composables/useSession'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// AccessNotice says that a login in front of the service no longer lets the page through (api/access.ts). It does not
// reload the page by itself: a page that is open may hold text that is not saved, and signing in again in another tab
// is enough to go on with it.
const session = useSession()

const message = computed(() => {
  switch (session.access.value) {
    case 'ended':
      return session.isSignedIn.value
        ? 'Your sign-in has ended. Open ToneSmith in another tab to sign in again and go on here, or reload the page, which loses what is not saved.'
        : 'Your sign-in has ended. Reload the page to sign in again.'
    case 'refused':
      return 'You have no access to this ToneSmith. Ask its administrator for it.'
    default:
      return ''
  }
})

const reload = () => window.location.reload()
</script>

<template>
  <div v-if="message" class="mx-auto flex max-w-[96rem] flex-wrap items-center gap-2 px-4 pt-4">
    <p role="alert" :class="alertVariants({ variant: 'destructive' })">{{ message }}</p>
    <button
      type="button"
      :class="buttonVariants({ variant: 'outline' })"
      data-action="reload"
      @click="reload"
    >
      Reload the page
    </button>
  </div>
</template>
