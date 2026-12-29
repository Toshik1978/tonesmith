import { cva } from 'class-variance-authority'

// buttonVariants gives the classes of a button, for a native <button> or a <RouterLink>. It is restyled from the button
// of shadcn-vue (MIT, see NOTICE). Use default for the one main action, outline for an ordinary one, destructive to
// confirm a loss, and link for a button that looks like a link.
//
// An unavailable button looks the same whether it is disabled or says so with aria-disabled (v-unavailable). Neither
// takes pointer events away: with aria-disabled the button takes the press and ignores it, and so keeps the focus.
export const buttonVariants = cva(
  [
    'inline-flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-md border',
    'text-center text-sm font-semibold',
    "[&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
    'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    'disabled:cursor-default disabled:border-border disabled:bg-muted disabled:text-muted-foreground disabled:no-underline',
    'aria-disabled:cursor-default aria-disabled:border-border aria-disabled:bg-muted aria-disabled:text-muted-foreground aria-disabled:no-underline',
  ],
  {
    variants: {
      variant: {
        default:
          'border-transparent bg-primary text-primary-foreground underline-offset-4 hover:underline',
        destructive:
          'border-transparent bg-destructive text-destructive-foreground underline-offset-4 hover:underline',
        outline: 'border-input bg-background text-foreground hover:bg-muted',
        ghost: 'border-transparent text-foreground hover:bg-muted',
        link: 'border-transparent text-primary underline underline-offset-4 hover:decoration-2',
      },
      size: {
        default: 'px-4 py-2',
        icon: 'min-w-11 p-2',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
)
