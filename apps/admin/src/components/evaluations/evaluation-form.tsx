import type { ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { Button } from '@everstack/ui/components'

const { Collapsible, CollapsibleContent, CollapsibleTrigger, Label } = ui

export const evaluationSheetContentClass =
  'flex h-[100vh] w-full flex-col overflow-hidden'

export const evaluationSheetBodyClass =
  'flex-1 space-y-5 overflow-y-auto px-6 py-5 scrollbar-macos'

export const evaluationSheetFooterClass =
  'flex-row items-center justify-end gap-2 px-6'

export const evaluationSheetSplitFooterClass =
  'flex-row items-center justify-between gap-2 px-6'

export const evaluationInputClass =
  'h-9 border-brand-main-600 bg-brand-main-900/60 text-sm text-brand-main-50 placeholder:text-brand-main-400 focus-visible:border-brand-main-300 focus-visible:ring-[var(--es-focus)] focus-visible:ring-[1px] light:bg-white'

export const evaluationTextareaClass =
  'min-h-24 border-brand-main-600 bg-brand-main-900/60 text-sm text-brand-main-50 placeholder:text-brand-main-400 focus-visible:border-brand-main-300 focus-visible:ring-[var(--es-focus)] focus-visible:ring-[1px] light:bg-white'

export const evaluationSelectTriggerClass =
  'h-9 min-w-0 w-full max-w-full border-brand-main-600 bg-brand-main-900/60 text-sm text-brand-main-100 light:bg-white'

export const evaluationSelectContentClass =
  'border-brand-main-600 bg-brand-main-900 text-brand-main-100 light:bg-white'

export const evaluationErrorClass =
  'rounded border border-danger-border bg-danger-surface p-3 text-sm text-danger'

export const evaluationPanelClass =
  'rounded border border-[var(--es-edge)] bg-brand-main-900/40 light:bg-white'

type EvaluationFieldProps = {
  label: ReactNode
  htmlFor?: string
  action?: ReactNode
  children: ReactNode
  className?: string
}

export function EvaluationField({
  label,
  htmlFor,
  action,
  children,
  className,
}: EvaluationFieldProps) {
  return (
    <div className={cn('min-w-0 space-y-2', className)}>
      <div className="flex min-h-5 flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <Label
          htmlFor={htmlFor}
          className="text-sm font-normal text-brand-main-50"
        >
          {label}
        </Label>
        {action}
      </div>
      {children}
    </div>
  )
}

type EvaluationInlineActionProps = {
  children: ReactNode
  onClick?: () => void
}

export function EvaluationInlineAction({
  children,
  onClick,
}: EvaluationInlineActionProps) {
  return (
    <Button
      type="button"
      variant="link"
      onClick={onClick}
      className="h-auto max-w-full whitespace-normal p-0 text-xs font-normal text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50"
    >
      {children}
    </Button>
  )
}

type EvaluationDisclosureProps = {
  label: ReactNode
  open: boolean
  onOpenChange: (open: boolean) => void
  children: ReactNode
  className?: string
}

export function EvaluationDisclosure({
  label,
  open,
  onOpenChange,
  children,
  className,
}: EvaluationDisclosureProps) {
  return (
    <Collapsible open={open} onOpenChange={onOpenChange} className={className}>
      <CollapsibleTrigger className="flex h-8 w-full items-center justify-between rounded border border-[var(--es-edge)] bg-[var(--es-control-bg)] px-3 text-left text-xs text-brand-main-200 transition-colors hover:bg-[var(--es-hover)]">
        <span>{label}</span>
        <ChevronRight
          className={cn(
            'h-3.5 w-3.5 text-brand-main-400 transition-transform',
            open && 'rotate-90',
          )}
        />
      </CollapsibleTrigger>
      <CollapsibleContent className="pt-4">
        <div className="space-y-4 border-l border-[var(--es-edge)] pl-4">
          {children}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}
