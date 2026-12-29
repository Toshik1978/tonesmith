import type { Directive, DirectiveBinding } from 'vue'

// unavailable makes a button take no press for now: while its request runs (busy), or while there is nothing to send.
// The button is not disabled natively, because a browser takes the keyboard focus from a button that is disabled, and
// the user starts again from the top of the page. It says it is not available instead (aria-disabled),
// keeps the focus, and ignores presses: also the Enter key in a field of its form, which a browser turns into a press
// on the submit button. It looks as a disabled button does (components/ui/button.ts).
//
// Use it in place of :disabled, as v-unavailable="busy". A button that stays unavailable for a reason the page explains
// may still be disabled natively.
function ignoreWhileUnavailable(event: Event) {
  if ((event.currentTarget as HTMLElement).getAttribute('aria-disabled') === 'true') {
    event.preventDefault()
    event.stopImmediatePropagation()
  }
}

// show says on the button whether it is available, as the value of the directive gives it.
function show(element: HTMLElement, { value }: DirectiveBinding<boolean>) {
  if (value) {
    element.setAttribute('aria-disabled', 'true')
  } else {
    element.removeAttribute('aria-disabled')
  }
}

export const vUnavailable: Directive<HTMLElement, boolean> = {
  // created runs before Vue adds the listeners of the template, so the press is stopped before any of them sees it.
  created(element, binding) {
    element.addEventListener('click', ignoreWhileUnavailable, { capture: true })
    show(element, binding)
  },
  updated: show,
}
