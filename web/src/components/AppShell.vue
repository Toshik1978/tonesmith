<script setup lang="ts">
import TopBar from './TopBar.vue'

// AppShell is the frame of every page: the top bar and the main area that holds the page (default slot).
</script>

<template>
  <div class="min-h-screen bg-base-100 text-base-content">
    <TopBar />
    <main class="mx-auto max-w-[96rem] p-4">
      <slot />
    </main>
  </div>
</template>
