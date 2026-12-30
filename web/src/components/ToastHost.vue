<script setup lang="ts">
import { computed, useId } from 'vue'
import { RouterLink } from 'vue-router'

import { focusAfterAction } from '../composables/focusAfterAction'
import { useToasts, type Toast, type ToastKind } from '../composables/useToasts'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// ToastHost shows the messages pushed through useToasts. It is mounted once, in App.vue. Both live regions are always
// in the page, because a screen reader announces only what is added to a region it already knows. They have no role
// of their own, so that a page's own alerts and statuses are not mixed up with them. Success and info messages are
// announced politely, errors at once. The regions hold the text only: the visible toasts, with their dismiss button,
// are outside them, so a toast is announced without its button. The button is described by its message instead. All of
// it is in one landmark, named Notifications.
const toasts = useToasts()
const idPrefix = useId()

const regions = computed((): { live: 'polite' | 'assertive'; toasts: Toast[] }[] => [
  {
    live: 'polite',
    toasts: toasts.items.value.filter((toast) => toast.kind !== 'error'),
  },
  {
    live: 'assertive',
    toasts: toasts.items.value.filter((toast) => toast.kind === 'error'),
  },
])

// The polite toasts come before the errors, as in the regions.
const visible = computed(() => regions.value.flatMap((region) => region.toasts))

function messageId(toast: Toast): string {
  return `${idPrefix}-toast-${toast.id}`
}

// cameFrom is the control that had the focus before it moved to the toasts.
let cameFrom: HTMLElement | null = null

function enter(event: FocusEvent) {
  const toastArea = event.currentTarget as HTMLElement
  const previous = event.relatedTarget
  if (!(previous instanceof Node && toastArea.contains(previous))) {
    cameFrom = previous instanceof HTMLElement ? previous : null
  }
}

// mainContent is the content of the page, made able to take the focus until the focus leaves it again: for good it
// would also take the focus of every click on an empty place.
function mainContent(): HTMLElement | null {
  const main = document.querySelector('main')
  if (main && !main.hasAttribute('tabindex')) {
    main.tabIndex = -1
    main.addEventListener('blur', () => main.removeAttribute('tabindex'), { once: true })
  }

  return main
}

// Removing the button that has the focus drops the focus on the page. It goes back to where it came from; when that is
// gone, to the modal dialog that shows the toasts, or else to the content of the page.
function dismiss(id: number, event: Event) {
  const hadFocus = event.currentTarget === document.activeElement
  toasts.dismiss(id)
  if (hadFocus) {
    void focusAfterAction(
      () => cameFrom,
      () => toasts.target.value,
      mainContent,
    )
  }
}

// follow takes the toast away, whose link leads to another page.
function follow(id: number) {
  toasts.dismiss(id)
  void focusAfterAction(mainContent)
}

const labels: Record<ToastKind, string> = { success: 'Success', info: 'Info', error: 'Error' }
const variants: Record<ToastKind, 'success' | 'info' | 'destructive'> = {
  success: 'success',
  info: 'info',
  error: 'destructive',
}
</script>

<template>
  <!-- In the page, or inside the modal dialog that has taken the toasts (see hostIn in useToasts). -->
  <Teleport :to="toasts.target.value ?? 'body'" :disabled="!toasts.target.value">
    <!-- One landmark holds all of it, so that a toast that stays is not content outside every landmark. -->
    <section aria-label="Notifications">
      <div v-for="region in regions" :key="region.live" :aria-live="region.live" class="sr-only">
        <p v-for="toast in region.toasts" :key="toast.id">
          {{ labels[toast.kind] }}: {{ toast.message }}
        </p>
      </div>
      <!-- The stack in the bottom right corner, above the bottom bar and the player where there are any. Without toasts
        it has no size, so it takes no click from the page. -->
      <div
        data-toasts
        class="fixed right-4 bottom-[calc(var(--bottom-space)+1rem)] z-50 flex w-max max-w-[min(24rem,calc(100%-2rem))] flex-col gap-2"
        @focusin="enter"
      >
        <div
          v-for="toast in visible"
          :key="toast.id"
          data-toast
          :class="alertVariants({ variant: variants[toast.kind] })"
          @pointerenter="toasts.hold(toast.id, 'pointer')"
          @pointerleave="toasts.release(toast.id, 'pointer')"
          @focusin="toasts.hold(toast.id, 'focus')"
          @focusout="toasts.release(toast.id, 'focus')"
        >
          <div class="min-w-0 flex-1">
            <p :id="messageId(toast)">
              <strong>{{ labels[toast.kind] }}:</strong> {{ toast.message }}
            </p>
            <RouterLink
              v-if="toast.link"
              :to="toast.link.to"
              class="inline-flex min-h-11 items-center underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              @click="follow(toast.id)"
              >{{ toast.link.label }}</RouterLink
            >
          </div>
          <!-- The negative margin keeps a toast of one line from growing as tall as its padding and the button. -->
          <button
            type="button"
            :class="[buttonVariants({ variant: 'ghost', size: 'icon' }), '-my-2 -me-2']"
            aria-label="Dismiss notification"
            :aria-describedby="messageId(toast)"
            @click="dismiss(toast.id, $event)"
          >
            <span aria-hidden="true">&times;</span>
          </button>
        </div>
      </div>
    </section>
  </Teleport>
</template>
