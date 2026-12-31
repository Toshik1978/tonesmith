// The classes of the fields of a form, each for the native element of its name, so that refs, labels and tests keep
// working. Those of the text fields are restyled from the input of shadcn-vue (MIT, see NOTICE).

const focus = 'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'

// What every field that is a box has. Its text is 1rem: a phone zooms in on a field with smaller text.
const box = `min-h-11 w-full min-w-0 rounded-md border border-input bg-background py-2 text-base text-foreground aria-invalid:border-destructive ${focus}`

// A box that takes a text. Only here is read-only: asked: to CSS a select and a file input are always read only.
const text = `${box} px-3 placeholder:text-muted-foreground read-only:bg-muted`

export const inputClass = text
export const textareaClass = text
// The arrow that a browser draws stands at the border, whatever the padding, so select-arrow (style.css) draws one.
// A select cannot be read-only: while its form is sent it is disabled, and looks as a read-only field.
export const selectClass = `${box} select-arrow pr-10 pl-3 cursor-pointer disabled:cursor-default disabled:bg-muted disabled:opacity-100`

// It cannot be read-only either. file: draws the button that the browser puts in the field.
export const fileInputClass = `${box} px-3 cursor-pointer disabled:cursor-default disabled:bg-muted file:mr-3 file:cursor-pointer file:rounded-md file:border-0 file:bg-muted file:px-3 file:py-0.5 file:text-sm file:font-semibold file:text-foreground`

// The browser draws a checkbox and a radio well in both themes, in the colour that accent- gives it. They are smaller
// than a finger: the label around one is the 44 px target.
const mark = `size-5 shrink-0 cursor-pointer accent-primary ${focus}`

export const checkboxClass = mark
export const radioClass = mark
