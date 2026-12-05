import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import { useEffect, useMemo, useState } from 'react'
import { Check, Code } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { IssueSort, IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { useIssues, writeErrorMessage } from '@/hooks/observability/use-issues'
import { getApiBaseUrl } from '@/lib/api-url'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'
import { CopyButton, QUIET_LINK, TextTabs } from './issues/pane-ui'
import { nodeSnippets, otelSnippets, pythonSnippets, type Snippet } from './issue-connect-snippets'

const { Button, Sheet, SheetTrigger, SheetHeader, SheetBody, SheetTitle, SheetDescription, Tooltip, TooltipProvider } = ui

// Issues are auto-detected from error spans, not created by hand. This sheet
// documents the ways an error reaches the Issues feed and checks that the
// first SDK error arrived. The snippets live in issue-connect-snippets.ts.

const LANGUAGES = [
  { key: 'python', label: 'Python', snippets: pythonSnippets },
  { key: 'node', label: 'Node', snippets: nodeSnippets },
  { key: 'otel', label: 'OpenTelemetry', snippets: otelSnippets },
] as const
type Language = (typeof LANGUAGES)[number]['key']

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  return (
    <div className="relative">
      <pre
        className={cn(
          'rounded-lg bg-[var(--es-hover)] py-2.5 pr-10 pl-3.5 font-mono text-[11.5px] leading-[1.65] text-brand-main-100',
          // Shell lines are one value each: wrap them, so a long endpoint is
          // read in full. Code keeps its line breaks and scrolls if it must.
          lang === 'bash' ? 'whitespace-pre-wrap [overflow-wrap:anywhere]' : 'overflow-x-auto',
        )}
      >
        {code}
      </pre>
      <CopyButton value={code} label="Copy code" className="absolute top-1.5 right-1.5" />
    </div>
  )
}

/** A step is a titled snippet and the untitled ones that follow it. */
function steps(snippets: Snippet[]): { title: string; parts: Snippet[] }[] {
  const out: { title: string; parts: Snippet[] }[] = []
  for (const s of snippets) {
    const last = out[out.length - 1]
    if (s.title || !last) out.push({ title: s.title ?? '', parts: [s] })
    else last.parts.push(s)
  }
  return out
}

function Steps({ snippets }: { snippets: Snippet[] }) {
  return (
    <ol className="space-y-6">
      {steps(snippets).map((step, i) => (
        <li key={step.title} className="grid grid-cols-[18px_minmax(0,1fr)] gap-x-2.5">
          <span aria-hidden className="font-mono text-xs leading-5 text-brand-main-450 tabular-nums">
            {i + 1}
          </span>
          <div className="min-w-0">
            <h3 className="text-[13px] leading-5 font-medium text-brand-main-50">{step.title}</h3>
            {step.parts.map((part, j) => (
              <div key={j} className={j > 0 ? 'mt-3.5' : undefined}>
                <p className="text-[12.5px] leading-[18px] text-brand-main-400">{part.note}</p>
                <div className="mt-2">
                  <CodeBlock code={part.code} lang={part.lang} />
                </div>
              </div>
            ))}
          </div>
        </li>
      ))}
    </ol>
  )
}

/** How often the sheet checks for the first SDK error while it is open. */
const VERIFY_POLL_MS = 5_000
const HOUR_MS = 60 * 60 * 1000

/**
 * The verify line: SDK-captured errors in the last hour, re-read while the
 * sheet is open, so wiring up the snippet shows up here without a reload.
 */
function VerifyStatus({ open, onSeeIssues }: { open: boolean; onSeeIssues: () => void }) {
  // The window is re-resolved on each poll so it keeps ending at "now".
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!open) return
    const id = window.setInterval(() => setNow(Date.now()), VERIFY_POLL_MS)
    return () => window.clearInterval(id)
  }, [open])
  const to = useMemo(() => new Date(now), [now])
  const from = useMemo(() => new Date(now - HOUR_MS), [now])
  const check = useIssues(
    { from, to, statusFilter: IssueStatus.UNSPECIFIED, sdkOnly: true, limit: 100, sort: IssueSort.RECENT },
    { enabled: open },
  )
  const received = (check.data?.issues ?? []).reduce((n, i) => n + Number(i.count), 0)
  const truncated = (check.data?.total ?? 0) > (check.data?.issues.length ?? 0)

  return (
    <div role="status" aria-live="polite" className="flex min-h-5 flex-wrap items-center gap-x-2 gap-y-1 text-[13px] leading-5">
      {check.isError && !check.data ? (
        <span className="text-danger">Could not check for errors: {writeErrorMessage(check.error)}</span>
      ) : received > 0 ? (
        <>
          <Check className="size-3.5 shrink-0 text-success" aria-hidden />
          <span className="text-brand-main-50">
            Received {received.toLocaleString('en-US')}
            {truncated ? '+' : ''} {received === 1 ? 'error' : 'errors'} from your code in the last hour
          </span>
          <button type="button" className={cn(QUIET_LINK, 'underline decoration-[var(--es-edge-strong)] underline-offset-[3px]')} onClick={onSeeIssues}>
            See issues
          </button>
        </>
      ) : (
        <>
          <span aria-hidden className="relative mx-[3px] grid size-2 shrink-0 place-items-center">
            <span className="absolute inset-0 animate-ping rounded-full bg-brand-main-300 opacity-40 motion-reduce:hidden" />
            <span className="size-1.5 rounded-full bg-brand-main-200" />
          </span>
          <span className="text-brand-main-100">Waiting for your first error</span>
          <span className="text-brand-main-450">checks every 5 seconds</span>
        </>
      )}
    </div>
  )
}

/**
 * `icon` is the quiet button in the tab row beside the time range; `cta` is
 * the primary button of the page's empty state.
 */
export function IssueConnectSheet({ variant = 'cta' }: { variant?: 'icon' | 'cta' }) {
  const [open, setOpen] = useState(false)
  const [language, setLanguage] = useState<Language>('python')
  const baseUrl = getApiBaseUrl()
  const current = LANGUAGES.find((l) => l.key === language) ?? LANGUAGES[0]
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      {variant === 'icon' ? (
        <Tooltip content="Connect SDK">
          <SheetTrigger asChild>
            <button type="button" aria-label="Connect SDK" className={QUIET_ICON_BUTTON}>
              <Code className="size-3.5" />
            </button>
          </SheetTrigger>
        </Tooltip>
      ) : (
        <SheetTrigger asChild>
          <Button size="sm" className="h-8 gap-1.5">
            <Code className="size-3.5" />
            Connect the SDK
          </Button>
        </SheetTrigger>
      )}
      <FloatingPanelContent side="right" className="flex w-full flex-col gap-0 sm:w-[600px] sm:max-w-[600px]">
        {/* The header row holds the title alone: it lays its children out in
            a row beside the close button. */}
        <SheetHeader className="min-w-0 flex-1 py-2.5">
          <SheetTitle>Send errors from your code</SheetTitle>
        </SheetHeader>
        <SheetBody className="flex-1 overflow-y-auto px-5 pt-4 pb-8">
          <TooltipProvider>
            <SheetDescription className="text-[13px] leading-5 !text-brand-main-300">
              Calls through the Everstack gateway already show up here. For everything else, report errors with the SDK.
            </SheetDescription>
            <div className="mt-4">
              <VerifyStatus open={open} onSeeIssues={() => setOpen(false)} />
            </div>
            <TextTabs
              label="Language"
              className="mt-6 -ml-2"
              idPrefix="connect-tab"
              panelId="connect-tabpanel"
              value={language}
              onChange={setLanguage}
              tabs={LANGUAGES.map((l) => ({ key: l.key, label: l.label }))}
            />
            <div role="tabpanel" id="connect-tabpanel" aria-labelledby={`connect-tab-${current.key}`} className="mt-4">
              <Steps snippets={current.snippets(baseUrl)} />
            </div>
          </TooltipProvider>
        </SheetBody>
      </FloatingPanelContent>
    </Sheet>
  )
}
