<script setup lang="ts">
import { RouterView } from 'vue-router'

import AppShell from './components/AppShell.vue'
import ToastHost from './components/ToastHost.vue'
</script>

<template>
  <AppShell>
    <RouterView />
  </AppShell>
  <!-- One host for the whole application, so that every page shows its messages the same way. -->
  <ToastHost />
</template>
