import * as React from "react"
import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "../../lib/utils.js"

const badgeVariants = cva(
  "flex items-center justify-center rounded border px-2 text-xs font-medium w-fit whitespace-nowrap shrink-0 [&>svg]:size-3 py-0.5 [&>svg]:pointer-events-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive transition-[color,box-shadow] overflow-hidden",
  {
    variants: {
      variant: {
        default:
          "border-transparent bg-brand-secondary-700/50 border-brand-secondary-700 text-white [a&]:hover:bg-brand-secondary-400/90",
        secondary:
          "border-transparent bg-brand-main-500 cursor-pointer text-brand-main-50 hover:text-brand-main-500 hover:bg-brand-secondary-700/50",
        chatType:
          "border-transparent w-fit font-semibold bg-blue-500/50 text-white [a&]:hover:bg-blue-500/90 border-blue-500",
        success:
          "border-transparent bg-emerald-900 text-white border-emerald-500",
        warning:
          "border-transparent bg-yellow-700/50 text-white [a&]:hover:bg-yellow-500/90 border-yellow-700",
        error:
          "border-transparent bg-rose-900 text-white border-rose-500",
        active:
          "border-transparent bg-brand-secondary-700/50 text-white [a&]:hover:bg-brand-secondary-700/90",
        destructive:
          "border-transparent bg-destructive text-white [a&]:hover:bg-destructive/90 focus-visible:ring-destructive/20 dark:focus-visible:ring-destructive/40 dark:bg-destructive/60",
        outline:
          "text-foreground [a&]:hover:bg-accent [a&]:hover:text-accent-foreground",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function Badge({
  className,
  variant,
  asChild = false,
  ...props
}: React.ComponentProps<"span"> &
  VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot : "span"

  return (
    <Comp
      data-slot="badge"
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  )
}

export { Badge, badgeVariants }
