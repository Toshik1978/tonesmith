<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { oidcFailureMessage } from '../api/oidcFailures'
import { passkeysSupported, signInWithPasskey } from '../api/passkeys'
import { fieldErrors } from '../api/problems'
import CodeStep from '../components/CodeStep.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import ProviderLinks from '../components/ProviderLinks.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { inputClass } from '../components/ui/field'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf } from '../composables/pageRequest'
import { alternatives } from '../composables/alternatives'
import { takeJoining } from '../composables/providerTrip'
import { keepReturnPath, keptReturnPath, returnPath } from '../composables/returnPath'
import { useEnterApp } from '../composables/useEnterApp'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSession } from '../composables/useSession'
import { useSignInProviders } from '../composables/useSignInProviders'
import { vUnavailable } from '../directives/unavailable'

const api = useApi()
const route = useRoute()
const router = useRouter()
const session = useSession()
const toldElsewhere = useGoneRefusal()

const email = ref('')
const password = ref('')
const submitting = ref(false)
const emailError = ref('')
const passwordError = ref('')
const formError = ref('')
// Set once the password of an account with an authenticator app was accepted: the code step takes the form's place.
const asksCode = ref(false)
const {
  status: optionsStatus,
  providers,
  passwordSignIn,
  passkeys,
  load: loadOptions,
} = useSignInProviders()
const loaded = computed(() => optionsStatus.value !== 'loading')
// What could not be read is not taken for off. Signing in must not depend on that request: whoever has no password has
// nothing but a passkey or a provider, and what is in fact off the server refuses in its own words.
const asksPassword = computed(
  () => optionsStatus.value === 'failed' || passwordSignIn.value === true,
)
const supported = passkeysSupported()
const offersPasskey = computed(() => supported && loaded.value && passkeys.value !== false)
// Whether there is a way to sign in besides the password.
const offersOther = computed(() => offersPasskey.value || providers.value.length > 0)

// The ways that are left while password sign-in is off.
const otherWays = computed(() => {
  const ways = [
    ...(offersPasskey.value ? ['a passkey'] : []),
    ...(providers.value.length > 0 ? ['one of these providers'] : []),
  ]

  return alternatives(ways)
})
// Set while the dialog of the browser is open.
const waiting = ref(false)

const heading = ref<HTMLElement | null>(null)
const emailInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const passkeyButton = ref<HTMLButtonElement | null>(null)

// Leaving the page closes the dialog of the browser, which would otherwise stay over the next one.
const left = new AbortController()
onBeforeUnmount(() => left.abort())

// A sign-in through a provider that failed comes back with the code of what went wrong.
const failedCode = typeof route.query.error === 'string' ? route.query.error : ''

// Where the visitor goes after signing in. A sign-in through a provider loses the address of this page, so it is kept
// for the way back; after one that failed, what was kept still holds.
const wanted = route.query.redirect ?? (failedCode ? keptReturnPath() : null)
keepReturnPath(wanted)

// Whether the visitor left this tab to join with an invite; any visit of this page ends that.
const joining = takeJoining()

// The refusal that said that password sign-in is off is no longer true once another try finds it on.
let refusedAsOff = ''
watch(passwordSignIn, (on) => {
  if (on && formError.value === refusedAsOff) {
    formError.value = ''
  }
})

const providersRetry = useRetryLoad(
  loadOptions,
  () => passkeyButton.value,
  () => heading.value,
)

onMounted(async () => {
  await loadOptions()
  if (failedCode) {
    // Said once the page is there, so that it is announced; the address is cleaned, so that a reload says it no more.
    formError.value = oidcFailureMessage(failedCode, { joining })
    const query = { ...route.query }
    delete query.error
    await router.replace({ query })
  }
})

const ids = { email: useId(), emailError: useId(), password: useId(), passwordError: useId() }

const {
  failed: accountNotLoaded,
  enter,
  retrying,
  retry,
} = useEnterApp(
  () => returnPath(router, wanted),
  () => heading.value,
)

async function submit() {
  if (submitting.value) {
    return
  }

  submitting.value = true
  emailError.value = passwordError.value = formError.value = ''
  accountNotLoaded.value = false

  const answer = await ask(() =>
    api.POST('/api/v1/auth/sign-in', {
      body: { email: email.value, password: password.value },
    }),
  )
  if (answer.response?.ok) {
    password.value = ''
    if (answer.data?.next === 'code') {
      asksCode.value = true
    } else {
      await enter()
    }
  } else {
    await showRefusal(answer)
  }
  submitting.value = false
  await focusAfterAction(
    () => button.value,
    () => heading.value,
  )
}

// A passkey signs in by itself, with no address and no code. It starts only when asked for: each start takes one of
// the places that the client's network has.
async function passkeySignIn() {
  if (submitting.value) {
    return
  }

  submitting.value = waiting.value = true
  emailError.value = passwordError.value = formError.value = ''
  accountNotLoaded.value = false

  const answer = await signInWithPasskey(api, left.signal)
  waiting.value = false
  if (answer === 'failed') {
    formError.value = 'The passkey could not be used. Try again.'
  } else if (answer !== 'cancelled') {
    if (answer.response?.ok) {
      password.value = ''
      // Whoever has left is signed in, and is not led anywhere.
      await (left.signal.aborted ? session.refresh() : enter())
    } else if (!toldElsewhere(answer, 'Signing in failed.')) {
      formError.value = reasonOf(answer, 'sign-ins in progress')
    }
  }
  submitting.value = false
  await focusAfterAction(
    () => passkeyButton.value,
    () => heading.value,
  )
}

// The started sign-in is over: only the password starts a new one, unless it was turned off.
async function codeExpired(reason: string, passwordOff?: boolean) {
  asksCode.value = false
  formError.value = reason
  if (passwordOff) {
    refusedAsOff = reason
    await loadOptions()
  }
  await focusAfterAction(
    () => passwordInput.value,
    () => heading.value,
  )
}

// showRefusal shows why the server refused the sign-in: next to a field that it finds malformed, and otherwise above
// the form. A wrong password and an unknown email get the same answer, so they get the same words here.
async function showRefusal(answer: Parameters<typeof reasonOf>[0]) {
  const fields = fieldErrors(answer.error)
  emailError.value = fields.email ?? ''
  passwordError.value = fields.password ?? ''
  if (emailError.value || passwordError.value) {
    await nextTick()
    ;(emailError.value ? emailInput : passwordInput).value?.focus()

    return
  }

  formError.value = reasonOf(answer)
  if (answer.error?.code === 'password_sign_in_off') {
    // It was turned off since the page asked: the form goes, and what is left takes its place.
    refusedAsOff = formError.value
    password.value = ''
    await loadOptions()
  } else if (answer.error?.code === 'invalid_credentials') {
    password.value = ''
    await nextTick()
    passwordInput.value?.focus()
  }
}
</script>

<template>
  <section aria-labelledby="sign-in-heading" class="mx-auto flex max-w-md flex-col gap-4">
    <h2 id="sign-in-heading" ref="heading" tabindex="-1" class="title-page">Sign in</h2>

    <p v-if="formError" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ formError }}
    </p>
    <LoadFailure
      v-if="accountNotLoaded"
      message="You are signed in, but your account could not be loaded."
      :busy="retrying"
      @retry="retry"
    />

    <LoadingMessage v-if="!loaded" text="Checking how you can sign in…" />
    <!-- Hidden and not removed while the account cannot be loaded: the code was accepted and is not asked again. -->
    <CodeStep
      v-else-if="asksCode"
      v-show="!accountNotLoaded"
      @done="enter"
      @expired="codeExpired"
    />
    <form v-else-if="asksPassword" class="flex flex-col gap-4" novalidate @submit.prevent="submit">
      <div class="flex flex-col gap-1">
        <label :for="ids.email" class="font-semibold"
          >Email<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.email"
          ref="emailInput"
          v-model="email"
          name="email"
          type="email"
          autocomplete="username"
          required
          :class="inputClass"
          :readonly="submitting"
          :aria-invalid="emailError ? 'true' : undefined"
          :aria-describedby="emailError ? ids.emailError : undefined"
        />
        <p v-if="emailError" :id="ids.emailError" class="text-destructive">{{ emailError }}</p>
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.password" class="font-semibold"
          >Password<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.password"
          ref="passwordInput"
          v-model="password"
          name="password"
          type="password"
          autocomplete="current-password"
          required
          :class="inputClass"
          :readonly="submitting"
          :aria-invalid="passwordError ? 'true' : undefined"
          :aria-describedby="passwordError ? ids.passwordError : undefined"
        />
        <p v-if="passwordError" :id="ids.passwordError" class="text-destructive">
          {{ passwordError }}
        </p>
      </div>
      <button ref="button" v-unavailable="submitting" type="submit" :class="buttonVariants()">
        Sign in
      </button>
    </form>

    <p v-else-if="offersOther">
      Password sign-in is turned off on this instance. Sign in with {{ otherWays }}.
    </p>
    <p v-else>
      Password sign-in is turned off on this instance, and no other way to sign in is available
      here. Ask an administrator for help.
    </p>

    <template v-if="loaded && !asksCode">
      <!-- The status takes no room while it is empty, so that the buttons stand evenly. -->
      <div v-if="offersOther" data-other-ways class="flex flex-col gap-2">
        <template v-if="offersPasskey">
          <button
            ref="passkeyButton"
            v-unavailable="submitting"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="passkeySignIn"
          >
            Sign in with a passkey
          </button>
          <p role="status" :class="waiting ? 'text-sm text-muted-foreground' : 'sr-only'">
            {{ waiting ? 'Waiting for your device…' : '' }}
          </p>
        </template>
        <ProviderLinks :providers="providers" intent="signin" action="Sign in with" />
      </div>
      <LoadFailure
        v-if="optionsStatus === 'failed'"
        message="The identity providers could not be loaded."
        :busy="providersRetry.retrying.value"
        @retry="providersRetry.retry"
      />
    </template>
  </section>
</template>
