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
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'

// PasswordRemoval removes the password of a user who has another way to sign in. The question names what goes with it.
const { removable, available, authenticator, passwordSignIn, reload } = defineProps<{
  // removable is whether the server says that another way to sign in remains without the password.
  removable: boolean
  // available is whether the instance can have passkeys, which the page suggests only then.
  available: boolean
  // authenticator is whether an app is set up, which goes with the password. The page knows it anew after each change,
  // which the signed-in user in memory does not.
  authenticator: boolean
  // passwordSignIn is whether password sign-in is on, null while that is not known.
  passwordSignIn: boolean | null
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
    <h4 :id="headingId" ref="heading" tabindex="-1" class="title-sub">Password</h4>

    <SignInAgain v-if="tooOld" action="Removing the password" next="remove it" />
    <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failure }}
    </p>

    <p v-if="!hasPassword && passwordSignIn">
      Your account has no password. You can set one under Account.
    </p>
    <p v-else-if="!hasPassword && passwordSignIn === false">
      Your account has no password. Password sign-in is turned off on this instance, so none can be
      set.
    </p>
    <p v-else-if="!hasPassword">Your account has no password.</p>
    <p v-else-if="!removable && passwordSignIn && available">
      Without your password nothing could sign you in, so it cannot be removed. Add a passkey or
      link an identity first.
    </p>
    <p v-else-if="!removable && passwordSignIn">
      Without your password nothing could sign you in, so it cannot be removed. Link an identity
      first.
    </p>
    <p v-else-if="!removable">
      {{
        passwordSignIn === false
          ? 'Password sign-in is turned off on this instance. Your password is kept. It'
          : 'Your password'
      }}
      cannot be removed while you have no passkey or linked identity that signs you in.
      {{ available ? 'Add a passkey or link an identity first.' : 'Link an identity first.' }}
    </p>
    <template v-else>
      <p v-if="passwordSignIn">
        Without a password, only your passkeys and linked identities sign you in. You can set a
        password again later.
      </p>
      <p v-else-if="passwordSignIn === false">
        Password sign-in is turned off on this instance, so your password signs you in nowhere now.
        Only your passkeys and linked identities sign you in.
      </p>
      <p v-else>Without a password, only your passkeys and linked identities sign you in.</p>
      <RecentSignInHint action="Removing the password" />
      <div>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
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
      <p>Your other sessions end. You then sign in with a passkey or a linked identity.</p>
      <p v-if="!supported">
        This browser cannot use passkeys: after signing out you could not sign in here again, unless
        you have linked an identity.
      </p>
    </ConfirmDialog>
  </section>
</template>
