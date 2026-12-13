import { ListEmpty } from '@/components/layout/shell/list-empty'
import { LogIn, LogOut } from 'lucide-react'
import { ui } from '@everstack/ui'
import { NavigationButtons } from '../common/navigation-buttons'
import { JsonViewer } from '@/ui/json-viewer'
import { cn } from '@everstack/utils/functions/cn'
import {
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
} from '@/components/evaluations/evaluation-form'

const { Sheet, SheetHeader, SheetBody, SheetContent, SheetTitle, Badge } = ui

const statusMap: Record<string, { className: string; label: string }> = {
  pending: { className: 'bg-warning-surface-strong text-warning', label: 'Pending' },
  running: { className: 'bg-info-surface-strong text-info', label: 'Running' },
  completed: {
    className: 'bg-success-surface-strong text-success',
    label: 'Completed',
  },
  failed: { className: 'bg-danger-surface-strong text-danger', label: 'Failed' },
}

function isNonEmpty(val: unknown): val is Record<string, unknown> {
  return (
    !!val && typeof val === 'object' && Object.keys(val as object).length > 0
  )
}

interface EvalItemSheetProps {
  item: any | null
  open: boolean
  onClose: () => void
  onPrevious: () => void
  onNext: () => void
  canGoPrevious: boolean
  canGoNext: boolean
}

export function EvalItemSheet({
  item,
  open,
  onClose,
  onPrevious,
  onNext,
  canGoPrevious,
  canGoNext,
}: EvalItemSheetProps) {
  if (!item) return null

  const status = statusMap[item.status?.toLowerCase()] ?? statusMap.pending
  const hasInput = isNonEmpty(item.input)
  const hasOutput = isNonEmpty(item.output)
  const hasExpectedOutput = isNonEmpty(item.expectedOutput)
  const hasScores = isNonEmpty(item.scores)
  const hasTokenUsage = isNonEmpty(item.tokenUsage)

  return (
    <Sheet open={open} onOpenChange={onClose}>
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-[760px]`}
      >
        <SheetHeader className="w-full">
          <SheetTitle className="w-full">
            <div className="flex w-full items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-2 py-2.5 text-sm font-semibold text-brand-main-50">
                <NavigationButtons
                  canGoPrevious={canGoPrevious}
                  canGoNext={canGoNext}
                  onPrevious={onPrevious}
                  onNext={onNext}
                  previousLabel="Previous item"
                  nextLabel="Next item"
                  iconClassName="size-3"
                />
                <span className="font-mono text-xs text-brand-main-200">
                  {item.id?.substring(0, 12)}...
                </span>
              </div>
              <Badge variant="secondary" className={status.className}>
                {status.label}
              </Badge>
            </div>
          </SheetTitle>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass}>
          <div className="space-y-4">
            {/* Overview */}
            <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
              <h3 className="text-[13px] font-medium text-brand-main-200">
                Overview
              </h3>
              <div className="grid grid-cols-3 gap-3 text-sm">
                <div className="space-y-1">
                  <div className="text-xs text-brand-main-400">
                    Status
                  </div>
                  <Badge variant="secondary" className={status.className}>
                    {status.label}
                  </Badge>
                </div>
                <div className="space-y-1">
                  <div className="text-xs text-brand-main-400">
                    Latency
                  </div>
                  <div className="font-mono text-xs text-brand-main-100">
                    {item.latencyMs ? `${item.latencyMs}ms` : '-'}
                  </div>
                </div>
                <div className="space-y-1">
                  <div className="text-xs text-brand-main-400">
                    Cost
                  </div>
                  <div className="font-mono text-xs text-brand-main-100">
                    {item.cost ? `$${Number(item.cost).toFixed(4)}` : '-'}
                  </div>
                </div>
                {item.traceId && (
                  <div className="space-y-1">
                    <div className="text-xs text-brand-main-400">
                      Trace ID
                    </div>
                    <div className="break-all font-mono text-xs text-brand-main-100">
                      {item.traceId}
                    </div>
                  </div>
                )}
                {item.datasetItemId && (
                  <div className="space-y-1">
                    <div className="text-xs text-brand-main-400">
                      Dataset item
                    </div>
                    <div className="break-all font-mono text-xs text-brand-main-100">
                      {item.datasetItemId}
                    </div>
                  </div>
                )}
              </div>
            </div>

            {/* Error */}
            {item.error && (
              <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
                <h3 className="text-sm font-semibold text-danger">Error</h3>
                <pre className="max-h-[150px] overflow-y-auto whitespace-pre-wrap rounded-md border border-danger-border bg-danger-surface p-3 text-xs text-danger scrollbar-macos">
                  {item.error}
                </pre>
              </div>
            )}

            {/* Scores */}
            {hasScores && (
              <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
                <h3 className="text-[13px] font-medium text-brand-main-200">
                  Scores
                </h3>
                <div className="grid grid-cols-3 gap-3">
                  {Object.entries(item.scores)
                    .filter(
                      ([name]) =>
                        !name.endsWith('_reason') && !name.endsWith('_error'),
                    )
                    .map(([name, value]) => {
                      const reason = item.scores[name + '_reason'] as
                        | string
                        | undefined
                      const error = item.scores[name + '_error'] as
                        | string
                        | undefined
                      return (
                        <div
                          key={name}
                          className="rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] p-3"
                        >
                          <div className="truncate text-xs text-brand-main-400">
                            {name}
                          </div>
                          <div
                            className={cn(
                              'mt-1 text-lg font-semibold tabular-nums',
                              value === true
                                ? 'text-success'
                                : value === false
                                  ? 'text-danger'
                                  : 'text-brand-main-50',
                            )}
                          >
                            {value === true
                              ? 'Pass'
                              : value === false
                                ? 'Fail'
                                : typeof value === 'number'
                                  ? value.toFixed(2)
                                  : String(value)}
                          </div>
                          {reason && (
                            <p className="mt-1.5 text-[11px] leading-relaxed text-brand-main-300">
                              {reason}
                            </p>
                          )}
                          {error && (
                            <p className="mt-1.5 text-[11px] leading-relaxed text-danger">
                              {error}
                            </p>
                          )}
                        </div>
                      )
                    })}
                </div>
              </div>
            )}

            {/* Token usage */}
            {hasTokenUsage && (
              <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
                <h3 className="text-[13px] font-medium text-brand-main-200">
                  Token usage
                </h3>
                <div className="grid grid-cols-3 gap-3 text-sm">
                  {item.tokenUsage.prompt_tokens != null && (
                    <div className="space-y-1">
                      <div className="text-xs text-brand-main-400">
                        Input
                      </div>
                      <div className="font-mono text-brand-main-100">
                        {Number(item.tokenUsage.prompt_tokens).toLocaleString()}
                      </div>
                    </div>
                  )}
                  {item.tokenUsage.completion_tokens != null && (
                    <div className="space-y-1">
                      <div className="text-xs text-brand-main-400">
                        Output
                      </div>
                      <div className="font-mono text-brand-main-100">
                        {Number(
                          item.tokenUsage.completion_tokens,
                        ).toLocaleString()}
                      </div>
                    </div>
                  )}
                  {item.tokenUsage.total_tokens != null && (
                    <div className="space-y-1">
                      <div className="text-xs text-brand-main-400">
                        Total
                      </div>
                      <div className="font-mono text-brand-main-100">
                        {Number(item.tokenUsage.total_tokens).toLocaleString()}
                      </div>
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* Input */}
            <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
              <h3 className="text-[13px] font-medium text-brand-main-200">
                Input
              </h3>
              {hasInput ? (
                <div className="max-h-[300px] overflow-auto rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] p-3 scrollbar-macos">
                  <JsonViewer
                    data={item.input}
                    collapsed={false}
                    showControls={true}
                  />
                </div>
              ) : (
                <ListEmpty compact icon={LogIn} title="No input">
                  This example has no recorded input.
                </ListEmpty>
              )}
            </div>

            {/* Output */}
            <div className="space-y-2 border-b border-[var(--es-edge)] pb-4">
              <h3 className="text-[13px] font-medium text-brand-main-200">
                Output
              </h3>
              {hasOutput ? (
                <div className="max-h-[300px] overflow-auto rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] p-3 scrollbar-macos">
                  <JsonViewer
                    data={item.output}
                    collapsed={false}
                    showControls={true}
                  />
                </div>
              ) : (
                <ListEmpty compact icon={LogOut} title="No output">
                  This example has no recorded output.
                </ListEmpty>
              )}
            </div>

            {/* Expected output */}
            {hasExpectedOutput && (
              <div className="space-y-2 pb-4">
                <h3 className="text-[13px] font-medium text-brand-main-200">
                  Expected output
                </h3>
                <div className="max-h-[300px] overflow-auto rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] p-3 scrollbar-macos">
                  <JsonViewer
                    data={item.expectedOutput}
                    collapsed={false}
                    showControls={true}
                  />
                </div>
              </div>
            )}
          </div>
        </SheetBody>
      </SheetContent>
    </Sheet>
  )
}
