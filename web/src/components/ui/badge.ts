import { cva } from 'class-variance-authority'

// badgeVariants gives the classes of a mark of a state or a tag, for a native <span> or <li>. It is restyled from the
// badge of shadcn-vue (MIT, see NOTICE). A badge is not a control, so it is only as high as its text.
export const badgeVariants = cva(
  'inline-flex max-w-full items-center rounded-md px-2 py-0.5 text-sm font-medium wrap-anywhere',
  {
    variants: {
      variant: {
        neutral: 'bg-muted text-foreground',
        accent: 'bg-accent text-accent-foreground',
        // On a place that has the accent ground itself.
        plain: 'bg-background text-foreground',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
)
