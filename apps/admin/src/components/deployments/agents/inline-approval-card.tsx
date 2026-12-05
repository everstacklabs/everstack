import { useEffect, useMemo, useState } from 'react'
import { AlertTriangle, Check, Loader2, ShieldCheck, X } from 'lucide-react'
import { ApprovalAction } from '@/server/agents'
import { useSubmitReview } from '@/hooks/deployments/use-agents'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { Button } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import {
  summarizeApprovalToolCall,
  type InlineApprovalToolCall,
} from './inline-approval-utils'

export type InlineApprovalStatus =
  | 'pending'
  | 'approved'
  | 'denied'
  | 'expired'
  | 'cancelled'

type InlineApprovalCardProps = {
  reviewId: string
  toolCalls: InlineApprovalToolCall[]
  status: InlineApprovalStatus
}

const statusPresentation: Record<
  Exclude<InlineApprovalStatus, 'pending'>,
  { label: string; icon: typeof Check; className: string }
> = {
  approved: {
    label: 'Approved',
    icon: Check,
    className: 'border-success-border bg-success-surface/70 text-success',
  },
  denied: {
    label: 'Denied',
    icon: X,
    className: 'border-danger-border bg-danger-surface/70 text-danger',
  },
  expired: {
    label: 'Expired',
    icon: AlertTriangle,
    className: 'border-warning-border bg-warning-surface/70 text-warning',
  },
  cancelled: {
    label: 'Cancelled',
    icon: X,
    className:
      'border-brand-main-600/50 bg-brand-main-800/50 text-white/55 light:text-black/55',
  },
}

type ApprovalToolCallDetailsProps = {
  toolCall: InlineApprovalToolCall
  workflowNames?: ReadonlyMap<string, string>
}

export function ApprovalToolCallDetails({
  toolCall,
  workflowNames,
}: ApprovalToolCallDetailsProps) {
  return (
    <div className="rounded border border-warning-border/70 bg-brand-main-950/35 px-3 py-2">
      <div className="font-mono text-xs font-medium text-warning">
        {toolCall.toolName}
      </div>
      <div className="mt-1 whitespace-pre-line break-words text-xs leading-5 text-white/60 light:text-black/60">
        {summarizeApprovalToolCall(toolCall, workflowNames)}
      </div>
      <details className="mt-2 text-xs text-white/55 light:text-black/55">
        <summary className="cursor-pointer select-none">
          Show full arguments
        </summary>
        <pre className="mt-2 max-h-56 overflow-auto whitespace-pre-wrap break-all rounded bg-brand-main-950/55 p-2 font-mono text-[11px] leading-4">
          {toolCall.toolArgs}
        </pre>
      </details>
    </div>
  )
}

export function InlineApprovalCard({
  reviewId,
  toolCalls,
  status,
}: InlineApprovalCardProps) {
  const submitReview = useSubmitReview()
  const { data: workflows = [] } = useWorkflows()
  const workflowNames = useMemo(
    () => new Map(workflows.map((workflow) => [workflow.id, workflow.name])),
    [workflows],
  )
  const [submittedAction, setSubmittedAction] = useState<ApprovalAction | null>(
    null,
  )
  const [submissionError, setSubmissionError] = useState<string | null>(null)

  useEffect(() => {
    setSubmittedAction(null)
    setSubmissionError(null)
  }, [reviewId])

  const submit = async (action: ApprovalAction) => {
    if (status !== 'pending' || submitReview.isPending || submittedAction)
      return
    setSubmissionError(null)
    try {
      const response = await submitReview.mutateAsync({ reviewId, action })
      if (!response.accepted) {
        throw new Error(response.message || 'The review was not accepted.')
      }
      // Do not mark the card approved or denied here. The stream's
      // approval.resolved event is the source of truth for resolved state.
      setSubmittedAction(action)
    } catch (error) {
      setSubmissionError(
        error instanceof Error
          ? error.message
          : 'The review could not be submitted.',
      )
    }
  }

  if (status !== 'pending') {
    const presentation = statusPresentation[status]
    const StatusIcon = presentation.icon
    return (
      <div
        className={cn('rounded-lg border px-3 py-2.5', presentation.className)}
      >
        <div className="flex items-center gap-2 text-sm font-medium">
          <StatusIcon className="h-4 w-4" aria-hidden="true" />
          Approval {presentation.label.toLowerCase()}
        </div>
        <div className="mt-2 space-y-2">
          {toolCalls.map((toolCall) => (
            <ApprovalToolCallDetails
              key={
                toolCall.toolCallId ||
                `${toolCall.toolName}-${toolCall.toolArgs}`
              }
              toolCall={toolCall}
              workflowNames={workflowNames}
            />
          ))}
        </div>
      </div>
    )
  }

  const controlsDisabled = submitReview.isPending || submittedAction !== null

  return (
    <section
      className="rounded-lg border border-warning-border bg-warning-surface/55 p-3.5"
      aria-labelledby={`approval-${reviewId}`}
    >
      <div className="flex items-start gap-3">
        <div className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-warning-surface-strong text-warning">
          <ShieldCheck className="h-4 w-4" aria-hidden="true" />
        </div>
        <div className="min-w-0 flex-1">
          <h3
            id={`approval-${reviewId}`}
            className="text-sm font-semibold text-white/90 light:text-black/90"
          >
            Approval needed
          </h3>
          <div className="mt-3 space-y-2">
            {toolCalls.map((toolCall) => (
              <ApprovalToolCallDetails
                key={
                  toolCall.toolCallId ||
                  `${toolCall.toolName}-${toolCall.toolArgs}`
                }
                toolCall={toolCall}
                workflowNames={workflowNames}
              />
            ))}
          </div>
          <p className="mt-3 text-xs text-warning/75">
            Denied automatically if nobody answers
          </p>
          {submissionError && (
            <p role="alert" className="mt-2 text-xs text-danger">
              {submissionError}
            </p>
          )}
          {submittedAction !== null && (
            <p className="mt-2 text-xs text-white/50 light:text-black/50">
              Decision sent. Waiting for confirmation from the session stream.
            </p>
          )}
          <div className="mt-3 flex flex-wrap gap-2">
            <Button
              type="button"
              size="sm"
              onClick={() => void submit(ApprovalAction.APPROVE)}
              disabled={controlsDisabled}
              aria-label="Approve requested agent actions"
            >
              {submitReview.isPending ? (
                <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />
              ) : (
                <Check className="mr-1.5 h-3.5 w-3.5" />
              )}
              Approve
            </Button>
            <Button
              type="button"
              size="sm"
              variant="destructive"
              onClick={() => void submit(ApprovalAction.DENY)}
              disabled={controlsDisabled}
              aria-label="Deny requested agent actions"
            >
              <X className="mr-1.5 h-3.5 w-3.5" />
              Deny
            </Button>
          </div>
        </div>
      </div>
    </section>
  )
}
