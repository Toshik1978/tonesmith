<script setup lang="ts">
import { onMounted, ref } from 'vue'

import { useSessionEnded } from '../composables/useSessionEnded'
import { useSignInAgain } from '../composables/useSignInAgain'

// RecentSignInHint says before a change that it needs a recent sign-in, and to a user who could not sign in again that
// they must not sign out for it. SignInAgain.vue answers the change once it was refused.
const { action } = defineProps<{
  // what needs it, at the start of a sentence, such as "Changing this".
  action: string
}>()

const sessionEnded = useSessionEnded()
const { canSignInAgain, check, help } = useSignInAgain()

// Nothing is said until the server was asked: "not known" would read as "could not".
const checked = ref(false)

onMounted(async () => {
  if ((await check()) === 'ended') {
    await sessionEnded()

    return
  }
  checked.value = true
})
</script>

<template>
  <p v-if="checked && canSignInAgain" class="text-sm text-muted-foreground">
    {{ action }} needs a recent sign-in: if you have not signed in within the last 5 minutes, you
    are asked to sign in again first.
  </p>
  <p v-else-if="checked" class="text-sm text-muted-foreground">
    {{ action }} needs a sign-in within the last 5 minutes. If yours is older, stay signed in and
    {{ help }}: signing out could lock you out.
  </p>
</template>
