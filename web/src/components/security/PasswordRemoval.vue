<script setup lang="ts">
import { computed, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import { passkeysSupported } from '../../api/passkeys'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import ConfirmDialog from '../ConfirmDialog.vue'
import RecentSignInHint from '../RecentSignInHint.vue'
import SignInAgain from '../SignInAgain.vue'

// PasswordRemoval removes the password of a user who has another way to sign in. The question names what goes with it.
const { removable, available, authenticator, reload } = defineProps<{
  // removable is whether the server says that another way to sign in remains without the password.
  removable: boolean
  // available is whether the instance can have passkeys. Without that, those the user has sign nobody in.
  available: boolean
  // authenticator is whether an app is set up, which goes with the password. The page knows it anew after each change,
  // which the signed-in user in memory does not.
  authenticator: boolean
  // reload has the page ask the server again how the account is protected.
  reload: () => Promise<void>
}>()

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const hasPassword = computed(() => session.user.value?.has_password === true)
const supported = passkeysSupported()

const asking = ref(false)
const busy = ref(false)
const failure = ref('')
const tooOld = ref(false)
const heading = ref<HTMLElement | null>(null)
const headingId = useId()

function question() {
  if (!busy.value) {
    asking.value = true
  }
}

async function remove() {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = ''
  tooOld.value = false
  const answer = await ask(() => api.DELETE('/api/v1/me/password'))
  if (answer.response?.ok) {
    toasts.success('Your password is removed.')
    const user = session.user.value
    if (user) {
      session.update({ ...user, has_password: false, has_authenticator: false })
    }
    await session.checkSignInAgain()
    await reload()
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Removing the password failed.')) {
    if (answer.error?.code === 'reconfirmation_required') {
      tooOld.value = true
    } else {
      failure.value = reasonOf(answer)
      // The page offered what the server refuses, so what it shows is out of date.
      if (answer.error?.code === 'last_sign_in_method') {
        await reload()
      }
    }
  }
  busy.value = false
  await focusAfterAction(() => heading.value)
}
</script>

<template>
  <section :aria-labelledby="headingId" class="flex flex-col gap-3">
    <h4 :id="headingId" ref="heading" tabindex="-1" class="font-semibold">Password</h4>

    <SignInAgain v-if="tooOld" action="Removing the password" next="remove it" />
    <p v-if="failure" role="alert" class="alert alert-error">{{ failure }}</p>

    <p v-if="!hasPassword">Your account has no password. You can set one under Account.</p>
    <p v-else-if="!available">
      This instance cannot use passkeys, so your password is your only way to sign in and cannot be
      removed.
    </p>
    <p v-else-if="!removable">
      Your password is your only way to sign in, so it cannot be removed. Add a passkey first.
    </p>
    <template v-else>
      <p>Without a password, only your passkeys sign you in. You can set a password again later.</p>
      <RecentSignInHint action="Removing the password" />
      <div>
        <button
          v-unavailable="busy"
          type="button"
          class="btn min-h-11"
          data-action="remove-password"
          @click="question"
        >
          Remove the password
        </button>
      </div>
    </template>

    <ConfirmDialog
      v-model:open="asking"
      title="Remove your password?"
      confirm="Remove the password"
      @confirm="remove"
    >
      <p v-if="authenticator">Your authenticator app and its recovery codes go with it.</p>
      <p>Your other sessions end. You then sign in with a passkey.</p>
      <p v-if="!supported">
        This browser cannot use passkeys: after signing out you could not sign in here again.
      </p>
    </ConfirmDialog>
  </section>
</template>
