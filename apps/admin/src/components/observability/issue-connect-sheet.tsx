import { useEffect, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { IssueSort, IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { useIssues } from '@/hooks/observability/use-issues'
import { getApiBaseUrl } from '@/lib/api-url'
import { nodeSnippets, otelSnippets, pythonSnippets, type Snippet } from './issue-connect-snippets'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'

const {
  Sheet,
  SheetTrigger,
  SheetContent,
  SheetHeader,
  SheetBody,
  SheetTitle,
  SheetDescription,
  Tabs,
  TabsList,
  TabsTrigger,
  TabsContent,
} = ui

// Issues are auto-detected from error spans, not created by hand. This sheet
// documents the ways an error reaches the Issues feed and checks that the
// first SDK error arrived. The snippets live in issue-connect-snippets.ts.

function CodeBlock({ code }: { code: string }) {
  const [copied, setCopied] = useState(false)
  const copy = () => {
    navigator.clipboard.writeText(code).then(
      () => {
        setCopied(true)
        toast.success('Copied to clipboard')
        setTimeout(() => setCopied(false), 1500)
      },
      () => toast.error('Could not copy'),
    )
  }
  return (
    <div className="group relative">
      <pre className="overflow-x-auto rounded border border-brand-main-700 bg-brand-main-900/70 p-3 font-mono text-[11px] leading-relaxed text-white/80 light:text-black/80">
        {code}
      </pre>
      <button
        type="button"
        onClick={copy}
        aria-label="Copy code"
        className="absolute right-2 top-2 rounded border border-brand-main-700 bg-brand-main-800 p-1.5 text-white/50 opacity-0 transition hover:text-white/90 light:text-black/50 light:hover:text-black/90 group-hover:opacity-100 focus-visible:opacity-100"
      >
        <Iconify.Icon icon={copied ? 'lucide:check' : 'lucide:copy'} className="size-3.5" />
      </button>
    </div>
  )
}

function SnippetList({ snippets }: { snippets: Snippet[] }) {
  return (
    <div className="space-y-4">
      {snippets.map((s) => (
        <div key={s.label} className="space-y-1.5">
          <div className="text-[11px] font-medium uppercase tracking-wide text-white/40 light:text-black/40">{s.label}</div>
          <CodeBlock code={s.code} />
        </div>
      ))}
    </div>
  )
}

/** How often the sheet checks for the first SDK error while it is open. */
const VERIFY_POLL_MS = 5_000
const HOUR_MS = 60 * 60 * 1000

/**
 * The verify step: SDK-captured errors in the last hour, re-read while the
 * sheet is open, so wiring up the snippet shows up here without a reload.
 */
function VerifyStatus({ open }: { open: boolean }) {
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

  let icon = 'lucide:loader-circle'
  let tone = 'text-white/55 light:text-black/55'
  let text = 'Waiting for your first error...'
  let sub = 'Run your code with one of the snippets below. This checks every few seconds.'
  if (check.isError && !check.data) {
    icon = 'lucide:circle-alert'
    tone = 'text-danger'
    text = 'Could not check for errors'
    sub = check.error?.message ?? 'Try again in a moment.'
  } else if (received > 0) {
    icon = 'lucide:circle-check'
    tone = 'text-success'
    text = `Received ${received.toLocaleString('en-US')}${truncated ? '+' : ''} ${received === 1 ? 'error' : 'errors'} from your code in the last hour`
    sub = 'They are grouped into issues on this page.'
  }
  return (
    <div className="flex items-start gap-2.5 rounded border border-brand-main-700 bg-brand-main-800/40 px-3 py-2.5" role="status" aria-live="polite">
      <Iconify.Icon icon={icon} className={`mt-0.5 size-4 shrink-0 ${tone} ${received === 0 && !check.isError ? 'animate-spin' : ''}`} />
      <div className="min-w-0">
        <div className={`text-xs font-medium ${tone}`}>{text}</div>
        <div className="mt-0.5 text-[11px] text-white/45 light:text-black/45">{sub}</div>
      </div>
    </div>
  )
}

export function IssueConnectSheet({ variant = 'cta' }: { variant?: 'topbar' | 'cta' }) {
  const [open, setOpen] = useState(false)
  const baseUrl = getApiBaseUrl()
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        {variant === 'topbar' ? (
          <Button size="sm" variant="outline" className="h-8 gap-1.5">
            <Iconify.Icon icon="lucide:code" className="size-3.5" />
            Connect SDK
          </Button>
        ) : (
          <Button size="sm" className="gap-1.5">
            <Iconify.Icon icon="lucide:code" className="size-3.5" />
            Connect the SDK
          </Button>
        )}
      </SheetTrigger>
      <SheetContent side="right" className="flex w-full flex-col gap-0 sm:min-w-[560px]">
        {/* The header row holds the title alone: it lays its children out in
            a row beside the close button, which squeezed the title into a
            one-word column next to the description. */}
        <SheetHeader className="min-w-0 flex-1 py-2.5">
          <SheetTitle>Send errors from your code</SheetTitle>
        </SheetHeader>
        <SheetBody className="flex-1 space-y-4 overflow-y-auto px-4 py-4">
          <SheetDescription className="text-xs leading-relaxed text-white/60 light:text-black/60">
            Failed LLM calls you proxy through the Everstack gateway already show up here. For code that does not go
            through the gateway, report errors with the SDK. Recurring failures with the same error signature become
            one tracked issue.
          </SheetDescription>
          <VerifyStatus open={open} />
          <Tabs defaultValue="python" className="w-full">
            <TabsList className="mb-4 grid w-full grid-cols-3">
              <TabsTrigger value="python">Python</TabsTrigger>
              <TabsTrigger value="node">Node</TabsTrigger>
              <TabsTrigger value="otel">OpenTelemetry</TabsTrigger>
            </TabsList>
            <TabsContent value="python">
              <SnippetList snippets={pythonSnippets(baseUrl)} />
            </TabsContent>
            <TabsContent value="node">
              <SnippetList snippets={nodeSnippets(baseUrl)} />
            </TabsContent>
            <TabsContent value="otel">
              <SnippetList snippets={otelSnippets(baseUrl)} />
            </TabsContent>
          </Tabs>
        </SheetBody>
      </SheetContent>
    </Sheet>
  )
}
