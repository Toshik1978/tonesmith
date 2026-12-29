import { cva } from 'class-variance-authority'

// alertVariants gives the classes of a box that tells a status, for a native <p> or <div>. It is restyled from the alert
// of shadcn-vue (MIT, see NOTICE). The box holds a line of text, or a text with a button or a link beside it, which
// moves below the text where the two do not fit.
//
// A status is never a filled block: the box has the pale ground of the status, and its colour for border and text.
// max-w-none lifts the line length that style.css sets for a <p> of the page.
export const alertVariants = cva(
  'flex max-w-none flex-wrap items-center gap-2 rounded-lg border px-4 py-3 text-sm wrap-anywhere',
  {
    variants: {
      variant: {
        destructive: 'border-destructive bg-destructive-soft text-destructive',
        warning: 'border-warning bg-warning-soft text-warning',
        success: 'border-success bg-success-soft text-success',
        info: 'border-info bg-info-soft text-info',
      },
    },
    defaultVariants: {
      variant: 'info',
    },
  },
)
