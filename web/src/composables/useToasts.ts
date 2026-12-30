import { computed, inject, shallowReadonly, shallowRef, watch, type InjectionKey } from 'vue'
import type { RouteLocationRaw } from 'vue-router'

export type ToastKind = 'success' | 'error' | 'info'

// ToastLink leads to what a toast is about.
export interface ToastLink {
  label: string
  to: RouteLocationRaw
}

export interface Toast {
  id: number
  kind: ToastKind
  message: string
  link?: ToastLink
}

export interface ToastOptions {
  // timeoutMs is how long the toast stays before it dismisses itself; 0 keeps it until it is dismissed.
  timeoutMs?: number
  // link is a shortcut only: the toast goes, so what it leads to has to be reached from the page as well.
  link?: ToastLink
}

// Errors stay longer than the other kinds because they say something the user has to act on.
const defaultTimeoutMs: Record<ToastKind, number> = { success: 5000, info: 5000, error: 10_000 }

// What holds a toast in place: the pointer is on it, or the keyboard focus is.
export type ToastHold = 'pointer' | 'focus'

// createToasts keeps the short messages shown over the page: a toast appears when pushed and goes away when it is
// dismissed or its timeout runs out. A toast that is held, by the pointer or by the focus, does not run out; its full
// time starts again when the last hold ends, so a user who is reading or reaching for the button is not cut off.
// ToastHost renders them.
export function createToasts() {
  const items = shallowRef<Toast[]>([])
  const timers = new Map<number, ReturnType<typeof setTimeout>>()
  // The time each toast that times out has when it is not held.
  const timeouts = new Map<number, number>()
  const holds = new Map<number, Set<ToastHold>>()
  let lastId = 0

  // A modal dialog makes everything outside it inert, so toasts shown in the page could be neither seen over the
  // dialog nor reached. A container that is modal takes the toasts with hostIn and gives them back when it is
  // released; the newest container wins.
  const containers = shallowRef<HTMLElement[]>([])
  const target = computed(() => containers.value.at(-1) ?? null)

  function hostIn(container: HTMLElement): () => void {
    containers.value = [...containers.value, container]

    return () => {
      containers.value = containers.value.filter((candidate) => candidate !== container)
    }
  }

  function dismiss(id: number) {
    clearTimeout(timers.get(id))
    timers.delete(id)
    timeouts.delete(id)
    holds.delete(id)
    items.value = items.value.filter((toast) => toast.id !== id)
  }

  function startTimer(id: number) {
    const timeoutMs = timeouts.get(id)
    if (timeoutMs !== undefined) {
      timers.set(
        id,
        setTimeout(() => dismiss(id), timeoutMs),
      )
    }
  }

  function hold(id: number, by: ToastHold) {
    if (!items.value.some((toast) => toast.id === id)) {
      return
    }
    const held = holds.get(id) ?? new Set<ToastHold>()
    held.add(by)
    holds.set(id, held)
    clearTimeout(timers.get(id))
    timers.delete(id)
  }

  function release(id: number, by: ToastHold) {
    const held = holds.get(id)
    if (!held?.delete(by) || held.size > 0) {
      return
    }
    holds.delete(id)
    startTimer(id)
  }

  // Moving a node in the document ends its hover and its focus without an event, so a hold would otherwise last for
  // ever. When the toasts move to another container, every hold ends and the timers start again.
  watch(target, () => {
    for (const id of holds.keys()) {
      holds.delete(id)
      startTimer(id)
    }
  })

  function push(kind: ToastKind, message: string, options: ToastOptions = {}): number {
    const id = ++lastId
    items.value = [...items.value, { id, kind, message, link: options.link }]

    const timeoutMs = options.timeoutMs ?? defaultTimeoutMs[kind]
    if (timeoutMs > 0) {
      timeouts.set(id, timeoutMs)
      startTimer(id)
    }

    return id
  }

  return {
    items: shallowReadonly(items),
    target,
    hostIn,
    push,
    success: (message: string, options?: ToastOptions) => push('success', message, options),
    error: (message: string, options?: ToastOptions) => push('error', message, options),
    info: (message: string, options?: ToastOptions) => push('info', message, options),
    dismiss,
    hold,
    release,
  }
}

export type Toasts = ReturnType<typeof createToasts>

// appToasts is the toasts of the running application.
export const appToasts = createToasts()

export const toastsKey: InjectionKey<Toasts> = Symbol('toasts')

// useToasts returns the toasts provided to the application, or the application's own when none are provided. Any page
// or component, signed in or not, pushes messages through it; ToastHost, mounted once in App.vue, shows them.
export function useToasts(): Toasts {
  return inject(toastsKey, appToasts)
}
