<script setup lang="ts">
import { badgeVariants } from '../ui/badge'

// SharedBadge marks what every user sees, beside its kind. Its place decides whether it is there.
</script>

<template>
  <span data-shared :class="badgeVariants()">Shared</span>
</template>
