/**
 * "What's wrong": the issue's diagnosis in plain words. A known-error rule
 * gives what happened (fact), the likely cause (marked as likely, in amber)
 * and the fix, with up to two actions. With no rule match it offers one AI
 * explanation on click, which runs on the workspace's own model provider.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { ArrowUpRight, Bot, Check, KeyRound, Loader2, Route as RouteIcon, Shield, Sparkles, ScanSearch } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { DiagnosisSource, type Diagnosis, type DiagnosisAction } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { useExplainIssue, writeErrorMessage } from '@/hooks/observability/use-issues'
import { replayBlock } from '@/lib/replay-privacy'
import { diagnosisActionTarget, type DiagnosisActionTarget } from './diagnosis'
import { DiagnosisText, QUIET_ACTION, QUIET_LINK, SectionHead } from './pane-ui'

const { Button, Tooltip } = ui

const ACTION_BUTTON = 'h-[30px] gap-1.5 px-2.5 text-[13px]'

function Row({ label, likely, children }: { label: string; likely?: boolean; children: ReactNode }) {
  return (
    <>
      <dt className={cn('pt-px text-[13px] leading-[1.65]', likely ? 'text-warning' : 'text-brand-main-450')}>{label}</dt>
      <dd className="min-w-0 text-sm leading-[1.55] text-brand-main-100">{children}</dd>
    </>
  )
}

const TARGET_ICON: Record<Exclude<DiagnosisActionTarget['type'], 'external'>, typeof Bot> = {
  agent: Bot,
  gateway_fallback: RouteIcon,
  guardrails: Shield,
  provider_keys: KeyRound,
}

/**
 * One diagnosis action. The first is a button, the rest are quiet. Where it
 * leads comes from the action's kind; the label is the server's.
 */
function ActionLink({ action, target, primary }: { action: DiagnosisAction; target: DiagnosisActionTarget; primary: boolean }) {
  const Icon = target.type === 'external' ? null : TARGET_ICON[target.type]
  const body = (
    <>
      {primary && Icon && <Icon className="size-3.5" />}
      {action.label}
      {target.type === 'external' && <ArrowUpRight className="size-3.5" />}
    </>
  )
  const link = (() => {
    switch (target.type) {
      case 'external':
        // The URL is the server's (a provider console page); replay records
        // no attribute of a blocked element.
        return (
          <a {...replayBlock} href={target.href} target="_blank" rel="noopener noreferrer" className={primary ? undefined : QUIET_ACTION}>
            {body}
          </a>
        )
      case 'agent':
        return (
          <Link to="/deployments/agents/$agentId/settings" params={{ agentId: target.agentId }} className={primary ? undefined : QUIET_ACTION}>
            {body}
          </Link>
        )
      case 'gateway_fallback':
        return (
          <Link to="/gateway/config" search={{ tab: 'load_balancer' }} className={primary ? undefined : QUIET_ACTION}>
            {body}
          </Link>
        )
      case 'guardrails':
        return (
          <Link to="/gateway/guardrails" className={primary ? undefined : QUIET_ACTION}>
            {body}
          </Link>
        )
      case 'provider_keys':
        return (
          <Link to="/vault/llm-providers" className={primary ? undefined : QUIET_ACTION}>
            {body}
          </Link>
        )
    }
  })()
  if (!primary) return link
  return (
    <Button asChild variant="outline" size="sm" className={ACTION_BUTTON}>
      {link}
    </Button>
  )
}

function DiagnosisBody({ diagnosis }: { diagnosis: Diagnosis }) {
  const actions = diagnosis.actions
    .map((action) => ({ action, target: diagnosisActionTarget(action) }))
    .filter((a): a is { action: DiagnosisAction; target: DiagnosisActionTarget } => a.target !== null && a.action.label.trim() !== '')
  return (
    <>
      <dl className="mt-3 grid grid-cols-[104px_minmax(0,1fr)] gap-y-2.5 @max-md:grid-cols-1 @max-md:gap-y-0.5 @max-md:[&>dd]:mb-2">
        {diagnosis.whatHappened && (
          <Row label="What happened">
            <DiagnosisText text={diagnosis.whatHappened} />
          </Row>
        )}
        {diagnosis.likelyCause && (
          <Row label="Likely cause" likely>
            <DiagnosisText text={diagnosis.likelyCause} />
            {diagnosis.causeNote && (
              <span className="text-brand-main-400">
                {' '}
                <DiagnosisText text={diagnosis.causeNote} codeClassName="text-brand-main-200" />
              </span>
            )}
          </Row>
        )}
        {diagnosis.fix && (
          <Row label="Fix">
            <DiagnosisText text={diagnosis.fix} />
          </Row>
        )}
      </dl>
      {actions.length > 0 && (
        <div className="mt-4 flex flex-wrap items-center gap-1.5 pl-[104px] @max-md:pl-0">
          {actions.map((a, i) => (
            <ActionLink key={`${a.action.kind}-${i}`} action={a.action} target={a.target} primary={i === 0} />
          ))}
        </div>
      )}
    </>
  )
}

function AskAssistant({ onAsk, asking }: { onAsk: () => void; asking: boolean }) {
  return (
    <button type="button" onClick={onAsk} disabled={asking} className={QUIET_LINK}>
      {asking ? <Loader2 className="animate-spin" /> : <Sparkles className="!text-brand-main-300" />}
      Ask Assistant
    </button>
  )
}

export function WhatsWrong({
  fingerprint,
  diagnosis,
  window,
  onAskAssistant,
  asking,
}: {
  fingerprint: string
  /** The rule's diagnosis, or the AI explanation fetched this session. */
  diagnosis?: Diagnosis
  /** The page's window, so an explanation reads the same events. */
  window: { from: Date; to: Date }
  onAskAssistant: () => void
  asking: boolean
}) {
  const explain = useExplainIssue(fingerprint)
  const ai = diagnosis?.source === DiagnosisSource.AI

  const source = !diagnosis ? null : ai ? (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <span className="shrink-0">AI explanation</span>
      {diagnosis.model && <span className="truncate font-mono text-[11.5px] text-brand-main-200">{diagnosis.model}</span>}
    </span>
  ) : (
    <Tooltip content="Matched by a rule, no AI involved">
      <span className="inline-flex shrink-0 cursor-default items-center gap-1.5">
        <Check className="size-3 text-brand-main-400" />
        Known error
      </span>
    </Tooltip>
  )

  return (
    <section aria-label="What's wrong">
      <SectionHead
        title="What’s wrong"
        aside={
          <>
            {source}
            <AskAssistant onAsk={onAskAssistant} asking={asking} />
          </>
        }
      />
      {diagnosis ? (
        <DiagnosisBody diagnosis={diagnosis} />
      ) : (
        <>
          <ListEmpty compact icon={ScanSearch} title="No known pattern">
            This error does not match a known issue.
          </ListEmpty>
          <div className="mt-4 flex flex-wrap items-center gap-x-3 gap-y-2">
            <Button
              variant="outline"
              size="sm"
              className={ACTION_BUTTON}
              disabled={explain.isPending}
              onClick={() => explain.explain({ from: window.from, to: window.to })}
            >
              {explain.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <Sparkles className="size-3.5" />}
              {explain.isPending ? 'Explaining…' : 'Explain with AI'}
            </Button>
            <span className="text-xs text-brand-main-450">
              Runs once on your workspace’s own model provider, and uses its tokens.
            </span>
          </div>
          {explain.error && !explain.isPending && (
            <p role="alert" className="mt-2.5 text-[13px] leading-relaxed text-danger">
              {writeErrorMessage(explain.error)}
            </p>
          )}
        </>
      )}
    </section>
  )
}
