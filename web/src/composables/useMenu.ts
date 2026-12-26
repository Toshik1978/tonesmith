import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

// useMenu runs a menu that opens under its button, over the page. area holds the button and what it opens. It closes
//
// - on Escape, which gives the focus back to the button;
// - when the focus moves to something outside it: a user who tabs past an open menu would keep working under it. The
//   focus stays where it went. A focus that moves to nothing (relatedTarget is null) is no reason to close: it is a
//   press on something that cannot take the focus, or the window being left;
// - on a press outside it.
//
// The component puts the listeners that are returned on the area (v-on), and aria-expanded and aria-controls on the
// button. close is what Escape does, for the component to call.
export function useMenu(area: Ref<HTMLElement | null>, button: Ref<HTMLElement | null>) {
  const open = ref(false)

  function close() {
    if (open.value) {
      open.value = false
      button.value?.focus()
    }
  }

  function closeOutside(target: EventTarget | null) {
    if (target instanceof Node && !area.value?.contains(target)) {
      open.value = false
    }
  }

  const onPress = (event: Event) => closeOutside(event.target)
  onMounted(() => document.addEventListener('pointerdown', onPress))
  onBeforeUnmount(() => document.removeEventListener('pointerdown', onPress))

  const listeners = {
    keydown: (event: KeyboardEvent) => event.key === 'Escape' && close(),
    focusout: (event: FocusEvent) => closeOutside(event.relatedTarget),
  }

  return { open, close, listeners }
}
