// jsdom does not implement the dialog element's methods. installDialogPolyfill gives dialog elements the parts of
// showModal and close that the application depends on: the open attribute and the close event. It does not model the
// top layer, inertness or the focus the browser moves, which the tests that need them arrange themselves. It also
// gives elements checkVisibility, which jsdom has none of: false when the element or an ancestor has the hidden
// attribute, true otherwise, and nothing of the styles. It returns a function that removes the polyfill again.
export function installDialogPolyfill(): () => void {
  const prototype = HTMLDialogElement.prototype
  const original = { showModal: prototype.showModal, close: prototype.close }
  const elements = Element.prototype as { checkVisibility?: Element['checkVisibility'] }
  const originalCheckVisibility = elements.checkVisibility

  prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '')
  }
  prototype.close = function close(this: HTMLDialogElement) {
    if (this.hasAttribute('open')) {
      this.removeAttribute('open')
      this.dispatchEvent(new Event('close'))
    }
  }
  elements.checkVisibility = function checkVisibility(this: Element) {
    return this.closest('[hidden]') === null
  }

  return () => {
    prototype.showModal = original.showModal
    prototype.close = original.close
    if (originalCheckVisibility) {
      elements.checkVisibility = originalCheckVisibility
    } else {
      delete elements.checkVisibility
    }
  }
}
