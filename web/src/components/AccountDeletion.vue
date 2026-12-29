<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import type { components } from '../api/schema'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../composables/pageRequest'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useSignInProviders } from '../composables/useSignInProviders'
import { useToasts } from '../composables/useToasts'
import { vUnavailable } from '../directives/unavailable'
import DetailDialog from './DetailDialog.vue'
import LoadFailure from './LoadFailure.vue'
import LoadingMessage from './LoadingMessage.vue'
import SignInAgain from './SignInAgain.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'
import { inputClass } from './ui/field'

// AccountDeletion lets the signed-in user delete their account and everything it owns. It asks in a dialog, where the
// user types a word and gives their password; a user without a password, and everybody while password sign-in is off,
// is not asked for one, and the server says whether their sign-in is recent enough. Whether it is off is read first, so
// the dialog has no form until then. The server ends the session with the account, so the page brings the client up to
// date, leads to the sign-in page and says that the account is gone. With a login in front of the service there is
// nothing to confirm with but the word, and no sign-in page: the application then shows only that the account is deleted.
const api = useApi()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

// The word that the contract asks for.
const confirmation = 'DELETE' satisfies components['schemas']['DeleteAccountRequest']['confirm']

const { status: optionsStatus, passwordSignIn, load: loadOptions } = useSignInProviders()
const optionsRetry = useRetryLoad(loadOptions, () => confirmInput.value)
// Whether the password confirms who asks: they have one and password sign-in is on.
const byPassword = computed(
  () => passwordSignIn.value === true && session.user.value?.has_password === true,
)

const ids = {
  password: useId(),
  passwordError: useId(),
  confirm: useId(),
  confirmError: useId(),
}

const open = ref(false)
const password = ref('')
const confirm = ref('')
const deleting = ref(false)
const passwordError = ref('')
const confirmError = ref('')
const formError = ref('')
// The sign-in is too old for a deletion: SignInAgain.vue then says what to do.
const needsSignIn = ref(false)

const heading = ref<HTMLElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const confirmInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const loadFailure = ref<InstanceType<typeof LoadFailure> | null>(null)

// Each opening of the dialog is a showing of its own. A refusal that arrives in a later one is not shown in it.
let showing = 0

// Closing the dialog forgets what was typed, the password above all, and what was refused.
watch(open, (isOpen) => {
  if (isOpen) {
    if (!session.isExternal.value) {
      void loadOptions()
    }
  } else {
    showing++
    password.value = confirm.value = ''
    passwordError.value = confirmError.value = formError.value = ''
    needsSignIn.value = false
  }
})

async function focusRefused() {
  await nextTick()
  if (passwordError.value) {
    passwordInput.value?.focus()
  } else if (confirmError.value) {
    confirmInput.value?.focus()
  }
}

// showRefusal shows why the server refused the deletion, next to the field it is about when there is one.
async function showRefusal(answer: PageAnswer<unknown>) {
  if (answer.error?.code === 'reconfirmation_required') {
    needsSignIn.value = true

    return
  }
  if (answer.error?.code === 'invalid_credentials') {
    passwordError.value = reasonOf(answer)
    password.value = ''
  } else {
    const fields = fieldErrors(answer.error)
    // Password sign-in was turned on since the dialog opened: the server asks for the password, so the field is shown.
    if (fields.password && passwordSignIn.value === false) {
      await loadOptions()
      // The form is gone with the failure to read them: another try is where the user carries on.
      if (optionsStatus.value === 'failed') {
        await nextTick()
        loadFailure.value?.$el.querySelector('[data-action="retry"]')?.focus()

        return
      }
    }
    // A password was set since the page loaded, as in another tab: the server asks for it, so the field is shown.
    const user = session.user.value
    if (fields.password && user && !user.has_password) {
      session.update({ ...user, has_password: true, can_sign_in_again: true })
    }
    passwordError.value = fields.password ?? ''
    confirmError.value = fields.confirm ?? ''
  }

  if (!passwordError.value && !confirmError.value) {
    formError.value = reasonOf(answer, 'wrong passwords')
  }
  await focusRefused()
}

async function deleteAccount() {
  if (deleting.value) {
    return
  }

  passwordError.value = confirmError.value = formError.value = ''
  needsSignIn.value = false
  if (confirm.value !== confirmation) {
    confirmError.value = `Type ${confirmation} to confirm.`
    await focusRefused()

    return
  }

  deleting.value = true
  const mine = showing
  const answer = await ask(() =>
    api.POST('/api/v1/me/delete', {
      body: {
        confirm: confirmation,
        ...(byPassword.value ? { password: password.value } : {}),
      },
    }),
  )

  if (answer.response?.ok) {
    // Closed first, so that it does not show a user who is gone.
    open.value = false
    await nextTick()
    if (session.isExternal.value) {
      session.markDeleted()

      return
    }
    await session.refresh()
    await router.replace({ name: 'sign-in' })
    toasts.success('Your account and its data are deleted. You are signed out.')
  } else if (answer.response?.status === 401) {
    open.value = false
    await nextTick()
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, 'Deleting your account failed.', {
      closed: mine !== showing,
      tooMany: 'wrong passwords',
    })
  ) {
    await showRefusal(answer)
  }
  deleting.value = false
  await focusAfterAction(
    () => button.value,
    () => heading.value,
  )
}
</script>

<template>
  <section aria-labelledby="deletion-heading" class="flex flex-col gap-4">
    <h4 id="deletion-heading" ref="heading" tabindex="-1" class="title-sub">Delete your account</h4>
    <p>
      Your account and everything it owns are removed. This cannot be undone, so export your data
      first if you want to keep it.
    </p>
    <div>
      <button
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        data-action="delete-account"
        @click="open = true"
      >
        Delete account
      </button>
    </div>

    <DetailDialog v-model:open="open" title="Delete your account">
      <LoadingMessage
        v-if="!session.isExternal.value && optionsStatus === 'loading'"
        text="Checking how to confirm the deletion…"
      />
      <LoadFailure
        v-else-if="!session.isExternal.value && optionsStatus === 'failed'"
        ref="loadFailure"
        message="Whether a password is needed could not be loaded."
        :busy="optionsRetry.retrying.value"
        @retry="optionsRetry.retry"
      />
      <form v-else class="flex max-w-xl flex-col gap-4" novalidate @submit.prevent="deleteAccount">
        <p>
          This deletes your account and all your data at once<template
            v-if="!session.isExternal.value"
          >
            and signs you out everywhere</template
          >. It cannot be undone.
        </p>
        <p v-if="session.isExternal.value">
          You can still open ToneSmith afterwards: your next visit creates a new, empty account.
        </p>
        <SignInAgain
          v-if="needsSignIn"
          action="Deleting your account"
          next="delete it"
          @signed-out="open = false"
        />
        <p v-if="formError" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ formError }}
        </p>

        <div v-if="byPassword" class="flex flex-col gap-1">
          <label :for="ids.password" class="font-semibold"
            >Your password<span aria-hidden="true" class="font-normal"> (required)</span></label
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
            :readonly="deleting"
            :aria-invalid="passwordError ? 'true' : undefined"
            :aria-describedby="passwordError ? ids.passwordError : undefined"
          />
          <p v-if="passwordError" :id="ids.passwordError" class="text-destructive">
            {{ passwordError }}
          </p>
        </div>

        <div class="flex flex-col gap-1">
          <label :for="ids.confirm" class="font-semibold"
            >Type {{ confirmation }} to confirm<span aria-hidden="true" class="font-normal">
              (required)</span
            ></label
          >
          <input
            :id="ids.confirm"
            ref="confirmInput"
            v-model="confirm"
            name="confirm"
            type="text"
            autocomplete="off"
            autocapitalize="characters"
            spellcheck="false"
            required
            :class="inputClass"
            :readonly="deleting"
            :aria-invalid="confirmError ? 'true' : undefined"
            :aria-describedby="confirmError ? ids.confirmError : undefined"
          />
          <p v-if="confirmError" :id="ids.confirmError" class="text-destructive">
            {{ confirmError }}
          </p>
        </div>

        <div class="flex flex-wrap gap-2">
          <button
            ref="button"
            v-unavailable="deleting"
            type="submit"
            :class="buttonVariants({ variant: 'destructive' })"
          >
            Delete my account
          </button>
          <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
            Cancel
          </button>
        </div>
      </form>
    </DetailDialog>
  </section>
</template>
