<script setup lang="ts">
import { onMounted, ref } from 'vue'

import { buttonVariants } from './ui/button'

// AccountDeleted takes the place of every page after a user deleted their account while a login in front of the service
// replaces the built-in one. Nothing of the page may ask the server again, because any request would create a new
// account; so it waits for the user to want one.
const heading = ref<HTMLElement | null>(null)

// The dialog that had the focus is gone.
onMounted(() => heading.value?.focus())

const startAnew = () => window.location.assign('/')
</script>

<template>
  <section class="flex flex-col items-start gap-4" aria-labelledby="deleted-heading">
    <h2 id="deleted-heading" ref="heading" tabindex="-1" class="title-page">
      Your account is deleted
    </h2>
    <p>
      Your account and its data are deleted. Opening ToneSmith again creates a new, empty account.
    </p>
    <button type="button" :class="buttonVariants()" @click="startAnew">
      Start with a new account
    </button>
  </section>
</template>
