<script setup lang="ts">
import { nextTick, ref, useId } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import CodeStep from '../components/CodeStep.vue'
import LoadFailure from '../components/LoadFailure.vue'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf } from '../composables/pageRequest'
import { returnPath } from '../composables/returnPath'
import { useEnterApp } from '../composables/useEnterApp'
import { vUnavailable } from '../directives/unavailable'

const api = useApi()
const route = useRoute()
const router = useRouter()

const email = ref('')
const password = ref('')
const submitting = ref(false)
const emailError = ref('')
const passwordError = ref('')
const formError = ref('')
// Set once the password of an account with an authenticator app was accepted: the code step takes the form's place.
const asksCode = ref(false)

const heading = ref<HTMLElement | null>(null)
const emailInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const ids = { email: useId(), emailError: useId(), password: useId(), passwordError: useId() }

const {
  failed: accountNotLoaded,
  enter,
  retrying,
  retry,
} = useEnterApp(
  () => returnPath(router, route.query.redirect),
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

// The started sign-in is over: only the password starts a new one.
async function codeExpired(reason: string) {
  asksCode.value = false
  formError.value = reason
  await nextTick()
  passwordInput.value?.focus()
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
  if (answer.error?.code === 'invalid_credentials') {
    password.value = ''
    await nextTick()
    passwordInput.value?.focus()
  }
}
</script>

<template>
  <section aria-labelledby="sign-in-heading" class="mx-auto flex max-w-md flex-col gap-4">
    <h2 id="sign-in-heading" ref="heading" tabindex="-1" class="text-lg font-semibold">Sign in</h2>

    <p v-if="formError" role="alert" class="alert alert-error">{{ formError }}</p>
    <LoadFailure
      v-if="accountNotLoaded"
      message="You are signed in, but your account could not be loaded."
      :busy="retrying"
      @retry="retry"
    />

    <!-- Hidden and not removed while the account cannot be loaded: the code was accepted and is not asked again. -->
    <CodeStep v-if="asksCode" v-show="!accountNotLoaded" @done="enter" @expired="codeExpired" />
    <form v-else class="flex flex-col gap-4" novalidate @submit.prevent="submit">
      <div class="flex flex-col gap-1">
        <label :for="ids.email" class="font-medium"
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
          class="input min-h-11 w-full"
          :readonly="submitting"
          :aria-invalid="emailError ? 'true' : undefined"
          :aria-describedby="emailError ? ids.emailError : undefined"
        />
        <p v-if="emailError" :id="ids.emailError" class="text-error">{{ emailError }}</p>
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.password" class="font-medium"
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
          class="input min-h-11 w-full"
          :readonly="submitting"
          :aria-invalid="passwordError ? 'true' : undefined"
          :aria-describedby="passwordError ? ids.passwordError : undefined"
        />
        <p v-if="passwordError" :id="ids.passwordError" class="text-error">{{ passwordError }}</p>
      </div>
      <button
        ref="button"
        v-unavailable="submitting"
        type="submit"
        class="btn btn-primary min-h-11"
      >
        Sign in
      </button>
    </form>
  </section>
</template>
