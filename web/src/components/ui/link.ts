// The classes of a link that stands alone, for a native <a> or <RouterLink>: it looks as a link in text, is a 44 px
// target and shows the focus as a button does.
export const linkClass =
  'inline-flex min-h-11 items-center text-primary underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'

// blockLinkClass is the same for one on the filled block of a kind of material: it and its focus outline have the colour
// of the text there.
export const blockLinkClass =
  'inline-flex min-h-11 items-center underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current'
