import { useEffect, useMemo, useState } from 'react'
import { AlertTriangle, Check, ShieldCheck, X } from 'lucide-react'
import { ApprovalAction } from '@/server/agents'
import { useSubmitReview } from '@/hooks/deployments/use-agents'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { Button } from '@everstack/ui/components'
import { Spinner } from '@/components/deployments/sandbox/status-line'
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

// A settled approval is history, not a call to act: every outcome is a
// neutral card, only its icon and word differ.
const statusPresentation: Record<
  Exclude<InlineApprovalStatus, 'pending'>,
  { label: string; icon: typeof Check }
> = {
  approved: { label: 'Approved', icon: Check },
  denied: { label: 'Denied', icon: X },
  expired: { label: 'Expired', icon: AlertTriangle },
  cancelled: { label: 'Cancelled', icon: X },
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
    <div className="es-raised rounded-md px-3 py-2">
      <div className="font-mono text-xs font-medium text-brand-main-100">
        {toolCall.toolName}
      </div>
      <div className="mt-1 whitespace-pre-line break-words text-xs leading-5 text-brand-main-300">
        {summarizeApprovalToolCall(toolCall, workflowNames)}
      </div>
      <details className="mt-2 text-xs text-brand-main-300">
        <summary className="cursor-pointer select-none transition-colors hover:text-brand-main-100">
          Show full arguments
        </summary>
        <pre className="mt-2 max-h-56 overflow-auto whitespace-pre-wrap break-all rounded-md bg-[var(--es-control-bg)] p-2 font-mono text-[11px] leading-4 text-brand-main-200 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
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
      <div className="es-raised rounded-lg px-3 py-2.5">
        <div className="flex items-center gap-2 text-sm font-medium text-brand-main-100">
          <StatusIcon className="size-4 text-brand-main-400" aria-hidden="true" />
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
        <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full bg-warning-surface-strong text-warning">
          <ShieldCheck className="size-4" aria-hidden="true" />
        </div>
        <div className="min-w-0 flex-1">
          <h3
            id={`approval-${reviewId}`}
            className="text-sm font-semibold text-brand-main-50"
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
            <p className="mt-2 flex items-center gap-1.5 text-xs text-brand-main-300">
              <Spinner className="size-3" />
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
                <Spinner className="size-3.5" />
              ) : (
                <Check className="size-3.5" />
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
              <X className="size-3.5" />
              Deny
            </Button>
          </div>
        </div>
      </div>
    </section>
  )
}
