<script setup lang="ts">
import TopBar from './TopBar.vue'

// AppShell is the frame of every page: the top bar and the main area that holds the page (default slot).
</script>

<template>
  <div class="min-h-screen bg-background text-foreground">
    <TopBar />
    <main class="mx-auto max-w-[96rem] px-4 pt-4 pb-[calc(var(--bottom-space)+1rem)]">
      <slot />
    </main>
  </div>
</template>
