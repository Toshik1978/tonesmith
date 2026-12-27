<script setup lang="ts">
import { computed } from 'vue'
import { RouterView } from 'vue-router'

import { takeOtherUserNote } from './api/expectedUser'
import AccessNotice from './components/AccessNotice.vue'
import AccountDeleted from './components/AccountDeleted.vue'
import AppShell from './components/AppShell.vue'
import ToastHost from './components/ToastHost.vue'
import { useSession } from './composables/useSession'
import { useToasts } from './composables/useToasts'

const session = useSession()

// A page that was reloaded because another account is signed in now says so, until the user dismisses it
// (expectedUser.ts).
const otherUserNote = takeOtherUserNote()
if (otherUserNote) {
  useToasts().info(otherUserNote, { timeoutMs: 0 })
}

// Without a user there is no page to show beside the notice that the access ended: the sign-in page is not for them.
const noticeAlone = computed(() => session.access.value !== 'open' && !session.isSignedIn.value)
</script>

<template>
  <AccessNotice />
  <AppShell>
    <AccountDeleted v-if="session.access.value === 'deleted'" />
    <RouterView v-else-if="!noticeAlone" />
  </AppShell>
  <!-- One host for the whole application, so that every page shows its messages the same way. -->
  <ToastHost />
</template>
