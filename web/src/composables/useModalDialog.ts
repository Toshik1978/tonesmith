import { onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

import { useToasts } from './useToasts'

// useModalDialog runs a native dialog element as a modal dialog. The owner decides when it is open: the dialog only
// asks to be closed, by setting open to false, on Escape or a click on the backdrop.
//
// The native element does the heavy lifting: showModal puts it in the top layer, makes the page behind it inert and
// handles Escape. On top of that the dialog keeps Tab inside it where a browser lets Tab reach its own controls, and
// returns the focus to whatever had it before the dialog opened. While it is open it also takes over the toasts (see
// useToasts), because the page behind a modal is inert and a toast there could be neither seen nor dismissed.
//
// The component puts dialog on its dialog element, with a tabindex of -1, and the listeners that are returned (v-on).
// It renders the content only while the dialog is open, in one box that fills the dialog element.
export function useModalDialog(open: Ref<boolean>, dialog: Ref<HTMLDialogElement | null>) {
  const toasts = useToasts()
  let opener: HTMLElement | null = null
  let releaseToasts: (() => void) | null = null

  const focusable =
    'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

  // controls are the controls Tab can reach: one that is hidden, or inside something inert, is never reached, so it
  // cannot be the one that Tab has to wrap at.
  function controls(): HTMLElement[] {
    return Array.from(dialog.value?.querySelectorAll<HTMLElement>(focusable) ?? []).filter(
      (control) =>
        control.checkVisibility({ visibilityProperty: true }) && !control.closest('[inert]'),
    )
  }

  function show() {
    const element = dialog.value
    if (!element || element.hasAttribute('open')) {
      return
    }

    opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
    element.showModal()
    releaseToasts = toasts.hostIn(element)
    // The browser puts the focus on the first control, or on the box itself when its text scrolls. The focus starts on
    // the first control either way, unless the content has put it on another control.
    const found = controls()
    if (!found.includes(document.activeElement as HTMLElement)) {
      found[0]?.focus()
    }
  }

  function hide() {
    // The toasts go back to the page even when the browser has already closed the dialog.
    releaseToasts?.()
    releaseToasts = null

    const element = dialog.value
    if (!element?.hasAttribute('open')) {
      return
    }

    element.close()
    if (opener?.isConnected) {
      opener.focus()
    }
    opener = null
  }

  function sync() {
    if (open.value) {
      show()
    } else {
      hide()
    }
  }

  onMounted(sync)
  onBeforeUnmount(hide)
  watch(open, sync, { flush: 'post' })

  // Escape is reported as a cancel event. The dialog does not close itself: its owner closes it, so that the open
  // state is never out of step with what is on screen. A file input in the dialog reports a choice that was cancelled by
  // an event of the same name, which is none of the dialog.
  function onCancel(event: Event) {
    if (event.target !== dialog.value) {
      return
    }
    event.preventDefault()
    open.value = false
  }

  // The browser closed the dialog by itself, which is not a case the owner has asked for. The close event is dispatched
  // asynchronously, so one that belongs to an earlier showing can arrive after the dialog was opened again: it is
  // ignored while the dialog is open.
  function onClose() {
    if (open.value && !dialog.value?.hasAttribute('open')) {
      open.value = false
    }
  }

  // A click whose target is the dialog element itself is a click on its backdrop, because the box fills everything
  // else. A press that began inside the box and was released over the backdrop, as when selecting text, is not.
  let pressedOnBackdrop = false

  function onPointerDown(event: PointerEvent) {
    pressedOnBackdrop = event.target === dialog.value
  }

  function onClick(event: MouseEvent) {
    if (event.target === dialog.value && pressedOnBackdrop) {
      open.value = false
    }
    pressedOnBackdrop = false
  }

  function onKeydown(event: KeyboardEvent) {
    if (event.key !== 'Tab') {
      return
    }

    const items = controls()
    const first = items[0]
    const last = items.at(-1)
    if (!first || !last) {
      return
    }

    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault()
      first.focus()
    }
  }

  return {
    cancel: onCancel,
    close: onClose,
    pointerdown: onPointerDown,
    click: onClick,
    keydown: onKeydown,
  }
}
