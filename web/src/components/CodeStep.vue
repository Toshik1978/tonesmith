<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import { ask, reasonOf } from '../composables/pageRequest'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useSession } from '../composables/useSession'
import { vUnavailable } from '../directives/unavailable'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'
import { inputClass } from './ui/field'

// CodeStep is the second step of a sign-in to an account with an authenticator app: one field for a code of the app or a
// recovery code. The browser holds the started sign-in in a cookie, so nothing of the first step is kept here or in the
// page that shows it. An accepted code has signed the user in, so after a recovery code the session knows them while the
// step says how many codes are left.
const { note = '' } = defineProps<{
  // note says what happened before the step, such as that a new password is set.
  note?: string
}>()
const emit = defineEmits<{
  // the user is signed in.
  done: []
  // the started sign-in is over, or the user has signed out again, for the reason given: only the password starts a new
  // one. passwordOff says that it cannot either, since password sign-in was turned off meanwhile.
  expired: [reason: string, passwordOff?: boolean]
}>()

const api = useApi()
const toldElsewhere = useGoneRefusal()
const session = useSession()

const code = ref('')
const submitting = ref(false)
// A refusal of the code is shown at its field, any other above the form.
const codeError = ref('')
const formError = ref('')
// Set once a code was accepted: nothing is sent again.
const accepted = ref(false)
// Set after a recovery code was used: how many are left.
const codesLeft = ref<number | null>(null)
let continued = false
let gone = false

const input = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const ids = { note: useId(), code: useId(), hint: useId(), error: useId(), left: useId() }

onMounted(() => input.value?.focus())
onBeforeUnmount(() => {
  gone = true
})

// The account menu offers Sign out while the step still says how many codes are left. Only a session that ended counts:
// a read of the account that fails, on Continue for one, leaves the user signed in.
watch(
  () => session.ends.value,
  () => {
    if (codesLeft.value !== null) {
      emit('expired', 'You are signed out.')
    }
  },
)

function proceed() {
  if (!continued) {
    continued = true
    emit('done')
  }
}

async function submit() {
  if (submitting.value || accepted.value) {
    return
  }

  submitting.value = true
  codeError.value = formError.value = ''
  const answer = await ask(() =>
    api.POST('/api/v1/auth/sign-in/code', { body: { code: code.value.trim() } }),
  )
  if (answer.data) {
    accepted.value = true
    await signedIn(answer.data)
  }
  submitting.value = false

  if (!answer.data && !toldElsewhere(answer, 'Signing in failed.')) {
    await refuse(answer)
  }
}

// signedIn goes on from an accepted code. The page that is told it is done asks the server who is signed in; where this
// step stays, or is gone already, it asks itself.
async function signedIn(data: { recovery_code_used: boolean; recovery_codes_left: number }) {
  if (!data.recovery_code_used && !gone) {
    proceed()

    return
  }

  await session.refresh()
  if (data.recovery_code_used) {
    codesLeft.value = data.recovery_codes_left
    await nextTick()
    button.value?.focus()
  }
}

async function refuse(answer: Parameters<typeof reasonOf>[0]) {
  if (answer.error?.code === 'sign_in_expired') {
    emit('expired', reasonOf(answer))

    return
  }
  if (answer.error?.code === 'password_sign_in_off') {
    emit('expired', reasonOf(answer), true)

    return
  }

  if (answer.error?.code === 'invalid_code') {
    codeError.value = reasonOf(answer)
    code.value = ''
  } else {
    codeError.value = fieldErrors(answer.error).code ?? ''
    formError.value = codeError.value ? '' : reasonOf(answer)
  }
  await nextTick()
  input.value?.focus()
}

function left(count: number): string {
  if (count === 0) {
    return 'You have no recovery codes left.'
  }

  return `You have ${count} recovery ${count === 1 ? 'code' : 'codes'} left.`
}
</script>

<template>
  <div v-if="codesLeft !== null" class="flex flex-col gap-4">
    <p :id="ids.left" :class="alertVariants({ variant: 'info' })">
      You signed in with a recovery code, which cannot be used again. {{ left(codesLeft) }}
    </p>
    <button
      ref="button"
      type="button"
      :class="buttonVariants()"
      :aria-describedby="ids.left"
      @click="proceed"
    >
      Continue
    </button>
  </div>

  <form v-else class="flex flex-col gap-4" novalidate @submit.prevent="submit">
    <p v-if="note" :id="ids.note">{{ note }}</p>
    <p
      v-if="formError"
      role="alert"
      data-form-error
      :class="alertVariants({ variant: 'destructive' })"
    >
      {{ formError }}
    </p>

    <div class="flex flex-col gap-1">
      <label :for="ids.code" class="font-semibold"
        >Code<span aria-hidden="true" class="font-normal"> (required)</span></label
      >
      <p :id="ids.hint" data-hint class="text-sm text-muted-foreground">
        The code that your authenticator app shows, or one of your recovery codes.
      </p>
      <!-- No keyboard of digits only: a recovery code has letters. -->
      <input
        :id="ids.code"
        ref="input"
        v-model="code"
        name="code"
        type="text"
        autocomplete="one-time-code"
        autocapitalize="none"
        spellcheck="false"
        required
        :class="inputClass"
        :readonly="submitting"
        :aria-invalid="codeError ? 'true' : undefined"
        :aria-describedby="
          [codeError ? ids.error : '', note ? ids.note : '', ids.hint].filter(Boolean).join(' ')
        "
      />
      <!-- An alert, as the field has the focus already when the code is sent with Enter. -->
      <p v-if="codeError" :id="ids.error" role="alert" data-field-error class="text-destructive">
        {{ codeError }}
      </p>
    </div>

    <button v-unavailable="submitting" type="submit" :class="buttonVariants()">Continue</button>
  </form>
</template>
