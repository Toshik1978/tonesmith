import { nextTick } from 'vue'

// usable says a control can take the focus where the user can see it: it is in the page, not disabled, and not hidden
// (behind a closed menu, for one).
function usable(element: HTMLElement | null | undefined): element is HTMLElement {
  return (
    element != null &&
    element.isConnected &&
    !element.matches(':disabled') &&
    element.checkVisibility?.() !== false
  )
}

// lost says the keyboard focus has nowhere useful to be: it is on the page itself, on a dialog that holds no control
// of its own, or on a control that was removed or disabled while the request ran.
function lost(active: Element | null): boolean {
  return (
    active === null ||
    active === document.body ||
    active instanceof HTMLDialogElement ||
    !active.isConnected ||
    active.matches(':disabled')
  )
}

// focusAfterAction gives the keyboard focus back after an action was answered, whatever the answer. A
// control that held the focus, such as a button of a confirmation or of a row of a list, takes it away when it goes,
// and the keyboard user starts again from the top of the page. (A button that stays keeps the focus by itself, see
// v-unavailable in directives/unavailable.ts.) Once the page is updated, the focus goes to the first of the controls
// that can take it: the button that asked, or when it is gone or disabled the heading of its section. The controls are
// given as functions because the page is only updated after the answer. When the user has moved the focus somewhere
// else in the meantime it stays there: the focus is only given back when it was lost.
export async function focusAfterAction(
  ...controls: Array<() => HTMLElement | null | undefined>
): Promise<void> {
  await nextTick()
  if (!lost(document.activeElement)) {
    return
  }

  for (const control of controls) {
    const element = control()
    if (usable(element)) {
      element.focus()

      return
    }
  }
}

// focusRefused gives the focus to the field of form that was refused, once the page shows why. A page with more than
// one form is used while an answer is awaited, so the focus stays where the user has moved it meanwhile.
export async function focusRefused(
  form: () => HTMLElement | null,
  field: () => { focus: () => void } | null,
): Promise<void> {
  await nextTick()
  const active = document.activeElement
  if (lost(active) || form()?.contains(active)) {
    field()?.focus()
  }
}
