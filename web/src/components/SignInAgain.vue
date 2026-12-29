<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { focusAfterAction } from '../composables/focusAfterAction'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { alternatives } from '../composables/alternatives'
import { useSignInAgain } from '../composables/useSignInAgain'
import { vUnavailable } from '../directives/unavailable'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// SignInAgain is the answer to a change that the server refused because the last sign-in is too old
// (reconfirmation_required). It leads the user through a sign-out to the sign-in page, which returns here, but only a
// user who could sign in again: everybody else would be locked out, so they are told to stay signed in and whom to
// ask. The answer can change at any time, so the server is asked before the button is shown, and once more when it is
// pressed, however long it has been there.
const { action, next } = defineProps<{
  // what was refused, at the start of a sentence, such as "Deleting your account".
  action: string
  // what to do after signing in again, such as "delete it".
  next: string
}>()
const emit = defineEmits<{
  // the user is signed out and is about to leave the page.
  signedOut: []
}>()

const route = useRoute()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const {
  canSignInAgain,
  check,
  reason,
  help,
  password: byPassword,
  passkey,
  identities,
} = useSignInAgain()

// The ways in of the user. An account with an authenticator app is asked for a code after the password, which whoever
// signs out has to have; a passkey and a provider ask for none of this instance.
const ways = computed(() => {
  const password = session.user.value?.has_authenticator
    ? 'your password and a code of your authenticator app or a recovery code'
    : 'your password'
  const ways = [
    ...(passkey.value ? ['your passkey'] : []),
    ...identities.value,
    ...(byPassword.value ? [password] : []),
  ]
  return alternatives(ways, ', or with ') || 'a linked identity'
})

const checked = ref(false)
const leaving = ref(false)
const failed = ref(false)
const message = ref<HTMLElement | null>(null)

// Whether the page or dialog that asked is gone: the user has then turned away from it, and is not signed out.
let gone = false
onBeforeUnmount(() => {
  gone = true
})

onMounted(async () => {
  if ((await check()) === 'ended') {
    await sessionEnded()

    return
  }
  checked.value = true
})

async function signInAgain() {
  if (leaving.value) {
    return
  }

  leaving.value = true
  failed.value = false
  await signOutToReturn()
  leaving.value = false
}

async function signOutToReturn() {
  const redirect = route.fullPath
  const answer = await check()
  if (gone) {
    return
  }
  if (answer === 'ended') {
    await sessionEnded()

    return
  }
  if (answer !== 'yes') {
    // The button goes, and the text that stays says why.
    await focusAfterAction(() => message.value)

    return
  }

  try {
    if (!(await session.signOut())) {
      await sessionEnded()

      return
    }
  } catch {
    failed.value = true

    return
  }

  emit('signedOut')
  await router.push({ name: 'sign-in', query: { redirect } })
}
</script>

<template>
  <div v-if="checked" :class="alertVariants({ variant: 'destructive' })">
    <!-- One column of its own: the alert lays its items in a row and centres them. -->
    <div class="flex flex-col items-start gap-2">
      <!-- The alert holds the message only, so that it is announced without the button. -->
      <div ref="message" role="alert" tabindex="-1">
        <p v-if="canSignInAgain">
          {{ action }} needs a recent sign-in. Sign in again with {{ ways }}, and then {{ next }}
          within 5 minutes.
        </p>
        <p v-else>
          {{ action }} needs a recent sign-in, but {{ reason }}. Stay signed in and {{ help }}.
        </p>
        <p v-if="failed">Signing out failed. Try again.</p>
      </div>
      <button
        v-if="canSignInAgain"
        v-unavailable="leaving"
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        data-action="sign-in-again"
        @click="signInAgain"
      >
        Sign out and sign in again
      </button>
    </div>
  </div>
</template>
