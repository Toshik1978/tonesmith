<script setup lang="ts">
import PasswordSignIn from '../../components/admin/PasswordSignIn.vue'

// The settings of the instance. Each has a control of its own that loads and saves it.
defineOptions({ name: 'AdminInstanceSettings' })
</script>

<template>
  <section aria-labelledby="instance-heading" class="flex flex-col gap-4">
    <h3 id="instance-heading" tabindex="-1" class="text-lg font-semibold">Instance settings</h3>
    <p>Settings that apply to everyone on this instance.</p>
    <PasswordSignIn />
  </section>
</template>
