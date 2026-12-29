<script setup lang="ts">
import { computed, onMounted, ref, useId, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { focusAfterAction } from '../composables/focusAfterAction'
import { useMenu } from '../composables/useMenu'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useSignInAgain } from '../composables/useSignInAgain'
import { useToasts } from '../composables/useToasts'
import { vUnavailable } from '../directives/unavailable'
import ConfirmDialog from './ConfirmDialog.vue'
import SectionNav from './SectionNav.vue'
import ThemePicker from './ThemePicker.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

const api = useApi()
const route = useRoute()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()

const user = computed(() => session.user.value)

const menuId = useId()
const area = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const { open, close, listeners } = useMenu(area, button)

// Going to another page closes the menu.
watch(
  () => route.fullPath,
  () => {
    open.value = false
  },
)

const signOutButton = ref<HTMLButtonElement | null>(null)
const signingOut = ref(false)
const signOutFailed = ref(false)
const signOutFailure = 'Signing out failed. Try again.'

watch(open, (isOpen) => {
  if (!isOpen) {
    signOutFailed.value = false
  }
})

// Whoever could not sign in again is warned before they are signed out: they may all the same, as a session on a
// shared computer must be endable.
const { check, reason, help } = useSignInAgain()
const warning = ref(false)

async function askToSignOut() {
  if (signingOut.value) {
    return
  }

  signingOut.value = true
  signOutFailed.value = false
  const answer = await check()
  // A session that has ended is told by the sign-out.
  if (answer === 'yes' || answer === 'ended') {
    await signOut()

    return
  }

  // Closed first, so that the question gives the focus back to the button of the menu.
  close()
  signingOut.value = false
  warning.value = true
}

async function signOut() {
  signingOut.value = true
  signOutFailed.value = false
  const signedIn = user.value?.id
  try {
    if (await session.signOut()) {
      // The menu gives the focus back to its button, which stays on every page.
      close()
      await router.push({ name: 'sign-in' })

      return
    }

    // It had ended before, as after a sign-out in another tab.
    await sessionEnded()
    // The same user has signed in again meanwhile, so nothing was signed out.
    if (signedIn !== undefined && user.value?.id === signedIn) {
      await sayFailed()

      return
    }
    close()
    await focusAfterAction(() => button.value)
  } catch {
    await sayFailed()
  } finally {
    signingOut.value = false
  }
}

// sayFailed says it in the menu, or where it can be read when the menu was closed meanwhile.
async function sayFailed() {
  if (!open.value) {
    toasts.error(signOutFailure)

    return
  }

  signOutFailed.value = true
  await focusAfterAction(
    () => signOutButton.value,
    () => button.value,
  )
}

// version is the version of the running service. It is a courtesy: when it cannot be fetched the menu
// simply leaves it out.
const version = ref('')

onMounted(async () => {
  try {
    const { data } = await api.GET('/api/v1/version')
    version.value = data?.version ?? ''
  } catch {
    // The server is unreachable; the version stays out of the menu.
  }
})
</script>

<template>
  <header class="border-b border-border bg-background">
    <div class="mx-auto flex max-w-[96rem] flex-wrap items-center gap-2 px-4 py-2">
      <h1 class="shrink-0 text-lg font-extrabold tracking-[-0.02em]">
        <RouterLink
          to="/"
          class="flex min-h-11 items-center gap-2 rounded-md px-1 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <img src="/icon.svg" alt="" width="24" height="24" />
          ToneSmith
        </RouterLink>
      </h1>
      <SectionNav />

      <!-- The account goes to a row of its own only when less than 8rem is left for it, as with text at 200 % in a
        narrow window: otherwise the name in its button would shrink to nothing. -->
      <div class="flex min-w-0 grow basis-32 justify-end">
        <div ref="area" class="relative min-w-0" v-on="listeners">
          <button
            ref="button"
            type="button"
            :class="[buttonVariants({ variant: 'ghost' }), 'max-w-full min-w-0']"
            :aria-label="user ? `Account: ${user.display_name}` : undefined"
            :aria-expanded="open"
            :aria-controls="menuId"
            @click="open = !open"
          >
            <!-- A name can be long. The title shows one that is cut; it is on the text, not on the button, because a
              screen reader would read it after the name of the button, which says it already. -->
            <span v-if="user" class="max-w-40 truncate" :title="user.display_name">{{
              user.display_name
            }}</span>
            <template v-else>Menu</template>
          </button>
          <div
            v-if="open"
            :id="menuId"
            data-menu
            class="absolute top-full right-0 z-20 mt-2 flex w-72 max-w-[calc(100vw-2rem)] flex-col gap-3 rounded-lg border border-border bg-background p-4"
          >
            <div v-if="user">
              <p class="font-semibold break-words">{{ user.display_name }}</p>
              <p class="text-sm break-all text-muted-foreground">{{ user.email }}</p>
            </div>
            <RouterLink
              v-if="user"
              to="/settings"
              :class="buttonVariants({ variant: 'outline' })"
              @click="close"
              >Settings</RouterLink
            >
            <ThemePicker />
            <template v-if="user && !session.isExternal.value">
              <p
                v-if="signOutFailed"
                role="alert"
                :class="alertVariants({ variant: 'destructive' })"
              >
                {{ signOutFailure }}
              </p>
              <button
                ref="signOutButton"
                v-unavailable="signingOut"
                type="button"
                :class="buttonVariants({ variant: 'outline' })"
                @click="askToSignOut"
              >
                Sign out
              </button>
            </template>
            <p v-if="version" class="text-sm text-muted-foreground">Version {{ version }}</p>
          </div>
        </div>
      </div>
    </div>
    <!-- Outside the menu, which closes when the focus leaves it. -->
    <ConfirmDialog v-model:open="warning" title="Sign out?" confirm="Sign out" @confirm="signOut">
      You can sign out, but {{ reason }}. Before you do, {{ help }}.
    </ConfirmDialog>
  </header>
</template>
