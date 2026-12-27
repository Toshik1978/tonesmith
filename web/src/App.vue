<script setup lang="ts">
import { RouterView } from 'vue-router'

import { takeOtherUserNote } from './api/expectedUser'
import AppShell from './components/AppShell.vue'
import ToastHost from './components/ToastHost.vue'
import { useToasts } from './composables/useToasts'

// A page that was reloaded because another account is signed in now says so, until the user dismisses it
// (expectedUser.ts).
const otherUserNote = takeOtherUserNote()
if (otherUserNote) {
  useToasts().info(otherUserNote, { timeoutMs: 0 })
}
</script>

<template>
  <AppShell>
    <RouterView />
  </AppShell>
  <!-- One host for the whole application, so that every page shows its messages the same way. -->
  <ToastHost />
</template>
