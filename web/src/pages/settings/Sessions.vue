<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'

import { useApi } from '../../api/client'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { usePageLoad } from '../../composables/usePageLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { alternatives } from '../../composables/alternatives'
import { useSignInAgain } from '../../composables/useSignInAgain'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'

// Sessions is where a signed-in user sees where they are signed in, and signs out everywhere.
defineOptions({ name: 'SettingsSessions' })

const api = useApi()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()
const {
  canSignInAgain,
  check,
  reason,
  help,
  password: byPassword,
  passkey,
  identities,
} = useSignInAgain()

const heading = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const {
  data: sessions,
  loadError,
  retrying,
  retry,
} = usePageLoad(
  async () => {
    const answer = await api.GET('/api/v1/me/sessions')
    if (answer.response.status === 401) {
      await sessionEnded()
    }

    return answer
  },
  'Your sessions could not be loaded.',
  () => heading.value,
)

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function formatted(value: string) {
  return dateTime.format(new Date(value))
}

// Signing out everywhere.
const busy = ref(false)
const confirming = ref(false)
const error = ref('')

let left = false
onBeforeUnmount(() => {
  left = true
})

// An account with an authenticator app is asked for a code after the password, which whoever signs out has to have. A
// passkey and a provider ask for none.
const secondStep = computed(() => {
  if (!session.user.value?.has_authenticator || !byPassword.value) {
    return ''
  }

  const code = 'a code of your authenticator app or a recovery code'
  const without = [...(passkey.value ? ['a passkey'] : []), ...identities.value]

  if (without.length === 0) {
    return `, with ${code}`
  }
  const ways = [...without.map((way) => `with ${way}`), `with your password and ${code}`]

  return `, ${alternatives(ways, ', or ')}`
})

// The question says when the user could not sign in again. They may sign out all the same: a session on a shared
// computer must be endable.
const consequence = computed(
  () =>
    `Every session of yours ends, including this one, ${
      canSignInAgain.value
        ? `and you sign in again on each device${secondStep.value}.`
        : `but ${reason.value}. Before you sign out, ${help.value}.`
    }`,
)

async function question() {
  if (busy.value) {
    return
  }

  busy.value = true
  error.value = ''
  if ((await check()) === 'ended') {
    await sessionEnded()
  } else {
    confirming.value = true
  }
  busy.value = false
}

// confirmed asks the server once more: who was told that they could sign in again, and by now could not, is asked anew.
async function confirmed() {
  if (busy.value) {
    return
  }

  busy.value = true
  const told = canSignInAgain.value
  const answer = await check()
  if (answer === 'ended') {
    await sessionEnded()
  } else if (told && answer !== 'yes') {
    if (left) {
      toasts.error(`You were not signed out, because ${reason.value}.`)
    }
    confirming.value = true
  } else {
    await endAll()
  }
  busy.value = false
}

// endAll ends every session of the user, this one included, so the server no longer knows them: the session is
// refreshed, which signs the shell out, and the user is led to the sign-in page.
async function endAll() {
  const answer = await ask(() => api.DELETE('/api/v1/me/sessions'))
  if (answer.response?.ok) {
    await session.refresh()
    await router.replace({ name: 'sign-in' })
    toasts.success('You are signed out everywhere.')

    return
  }
  if (answer.response?.status === 401) {
    await sessionEnded()

    return
  }
  if (!toldElsewhere(answer, 'Signing out everywhere failed.')) {
    error.value = reasonOf(answer)
  }
  await focusAfterAction(
    () => button.value,
    () => heading.value,
  )
}
</script>

<template>
  <section aria-labelledby="sessions-heading" class="flex flex-col gap-4">
    <h3 id="sessions-heading" ref="heading" tabindex="-1" class="title-section">Sessions</h3>
    <p>Where you are signed in. Signing out everywhere ends all of these, this one included.</p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!sessions" text="Loading your sessions…" />
    <!-- Each session is a block of its own, so that every detail fits a phone screen without scrolling sideways. -->
    <ul
      v-if="sessions"
      data-sessions-list
      role="list"
      aria-labelledby="sessions-heading"
      class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
    >
      <li
        v-for="item in sessions"
        :key="item.id"
        class="flex flex-col gap-2 rounded-lg border border-border p-4"
      >
        <p v-if="item.current" class="font-semibold">This session</p>
        <dl
          class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
        >
          <dt class="font-semibold">Device</dt>
          <dd class="break-words">
            {{ item.device || 'Unknown device' }}
          </dd>
          <dt class="font-semibold">Address</dt>
          <dd class="break-all">{{ item.ip ?? 'Unknown' }}</dd>
          <dt class="font-semibold">Signed in</dt>
          <dd>
            <time :datetime="item.created_at">{{ formatted(item.created_at) }}</time>
          </dd>
          <dt class="font-semibold">Last used</dt>
          <dd>
            <time :datetime="item.last_used_at">{{ formatted(item.last_used_at) }}</time>
          </dd>
        </dl>
      </li>
    </ul>

    <!-- Signing out everywhere does not depend on the list, and it is what a user needs after a suspected theft, which
         is also when the server may be failing: it is offered whether or not the list could be loaded. -->
    <p v-if="error" role="alert" :class="alertVariants({ variant: 'destructive' })">{{ error }}</p>
    <div>
      <button
        ref="button"
        v-unavailable="busy"
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        data-action="sign-out-everywhere"
        @click="question"
      >
        Sign out everywhere
      </button>
    </div>

    <ConfirmDialog
      v-model:open="confirming"
      title="Sign out everywhere?"
      confirm="Sign out everywhere"
      @confirm="confirmed"
    >
      {{ consequence }}
    </ConfirmDialog>
  </section>
</template>
