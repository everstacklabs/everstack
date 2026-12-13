import type { ComponentProps } from 'react'
import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'

type SelectionCardProps = Omit<ComponentProps<'button'>, 'aria-pressed' | 'type'> & {
  selected: boolean
  idleClassName: string
}

export function SelectionCard({
  selected,
  idleClassName,
  className,
  children,
  ...props
}: SelectionCardProps) {
  return (
    <button
      {...props}
      type="button"
      aria-pressed={selected}
      className={cn(
        'relative border transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--es-focus)]',
        className,
        'pr-8',
        selected ? 'border-[var(--es-selected-border)] bg-[var(--es-press)]' : idleClassName,
      )}
    >
      {children}
      {selected && (
        <Check aria-hidden className="absolute right-2 top-2 size-4 text-brand-main-50" />
      )}
    </button>
  )
}
