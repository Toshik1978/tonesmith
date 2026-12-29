<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

// LoadingMessage says that something loads, until the page takes it away. A live region that is put into the page with
// its words is not read out by every screen reader, so it comes empty and gets its words a moment later. What loads
// within that moment says nothing.
defineProps<{ text: string }>()

const moment = 100

const said = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
onMounted(() => {
  timer = setTimeout(() => (said.value = true), moment)
})
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <p role="status" class="text-muted-foreground">{{ said ? text : '' }}</p>
</template>
