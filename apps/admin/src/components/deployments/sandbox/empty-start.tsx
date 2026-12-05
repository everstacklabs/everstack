/**
 * The sandbox page before there are any sandboxes. The evs command is the
 * form: each underlined value opens its choices, the sentence underneath says
 * what the line will make, and "Start here" opens that sandbox's page before
 * it exists. Nothing is created from this screen.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Bot, Copy, Play } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS, SlidingTabsList } from '@/components/layout/shell/sliding-tabs'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useAgents } from '@/hooks/deployments/use-agents'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import {
  cliParts,
  cpuChoices,
  draftFrom,
  draftName,
  draftSearch,
  draftTemplate,
  DRAFT_AUTO_STOP_MINUTES,
  goParts,
  lineText,
  memoryChoices,
  nodeParts,
  pythonParts,
  type DraftField,
  type DraftSearch,
  type LinePart,
} from './command-line'
import { useLineColors, type LineLang } from './line-colors'
import { idleWords, memoryWords, networkWords, specWords, templateIncludes } from './sandbox-model'
import { useSandboxDraftOptions } from './use-sandbox-draft'

const {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  Tabs,
  TabsTrigger,
} = ui

const LANGS: { value: LineLang; label: string }[] = [
  { value: 'cli', label: 'evs CLI' },
  { value: 'node', label: 'Node' },
  { value: 'python', label: 'Python' },
  { value: 'go', label: 'Go' },
]

/**
 * `text` in its colours, starting `start` characters into the line. Words
 * never break inside themselves when the command wraps (a flag would break at
 * its own hyphens otherwise); within a word, each run of one colour is a span.
 */
function painted(text: string, start: number, colors: (string | undefined)[] | null): ReactNode {
  let offset = start
  return text.split(/(\s+)/).map((word, at) => {
    const from = offset
    offset += word.length
    if (!/\S/.test(word)) return word
    if (!colors) return <span key={at} className="whitespace-nowrap">{word}</span>
    const runs: ReactNode[] = []
    let runStart = 0
    for (let i = 1; i <= word.length; i += 1) {
      if (i === word.length || colors[from + i] !== colors[from + runStart]) {
        runs.push(
          <span key={runStart} style={{ color: colors[from + runStart] }}>
            {word.slice(runStart, i)}
          </span>,
        )
        runStart = i
      }
    }
    return <span key={at} className="whitespace-nowrap">{runs}</span>
  })
}

/** A value in the line that opens its choices when pressed. */
const TOKEN =
  'whitespace-nowrap rounded-sm text-brand-main-50 underline decoration-dashed decoration-[var(--es-edge-strong)] decoration-1 underline-offset-4 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)]'

interface Choice {
  value: string
  label: string
  meta?: string
}

function Token({
  name,
  text,
  value,
  choices,
  onChange,
}: {
  /** What the value is, for assistive tech: "Image". */
  name: string
  text: ReactNode
  value: string
  choices: Choice[]
  onChange: (value: string) => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" aria-label={name} className={TOKEN}>
          {text}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" sideOffset={6} className="min-w-64">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          {choices.map((choice) => (
            <DropdownMenuRadioItem key={choice.value} value={choice.value} className="gap-3 text-sm">
              <span className="text-brand-main-50">{choice.label}</span>
              {choice.meta && <span className="ml-auto pl-4 text-brand-main-400">{choice.meta}</span>}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function After({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[4rem_minmax(0,1fr)] gap-3 text-sm leading-6">
      <dt className="text-brand-main-450">{term}</dt>
      <dd className="text-brand-main-200">{children}</dd>
    </div>
  )
}

const Mono = ({ children }: { children: ReactNode }) => <span className="font-mono text-brand-main-100">{children}</span>

/** The agents that start sandboxes of their own, so the list will not surprise anyone. */
function AgentsLine() {
  const { data: agents } = useAgents()
  const names = (agents ?? [])
    .filter((agent) => Boolean(agent.sandboxConfig) || Boolean(agent.sandboxId))
    .map((agent) => agent.name)
    .filter(Boolean)
  if (names.length === 0) return null
  const shown = names.slice(0, 2)
  const more = names.length - shown.length
  return (
    <p className="mt-8 flex items-start gap-2 text-sm text-brand-main-400">
      <Bot aria-hidden className="mt-0.5 size-3.5 shrink-0" />
      <span>
        {shown.map((name, index) => (
          <span key={name}>
            {index > 0 && (more > 0 ? ', ' : ' and ')}
            <b className="font-medium text-brand-main-200" {...replayMask}>{name}</b>
          </span>
        ))}
        {more > 0 && ` and ${more} more`} {names.length === 1 ? 'starts' : 'start'} sandboxes here too when {names.length === 1 ? 'it runs' : 'they run'} code. You will see whose is whose.
      </span>
    </p>
  )
}

export function EmptyStart() {
  const navigate = useNavigate()
  const { can, isLoading: permissionsLoading } = usePermissions()
  const canCreate = can('resource:create')
  const options = useSandboxDraftOptions()
  const [search, setSearch] = useState<DraftSearch>({})
  const [lang, setLang] = useState<LineLang>('cli')
  const draft = useMemo(() => draftFrom(search, options.templates, options.limits), [search, options.templates, options.limits])
  const template = draftTemplate(draft, options.templates)
  const { fixedSizes, limits } = options

  const sdk = { fixedSizes, templateId: template?.id ?? `tpl_${draft.template}` }
  const parts: LinePart[] =
    lang === 'cli'
      ? cliParts(draft, { fixedSizes, machineClass: options.machineClass || undefined })
      : lang === 'node'
        ? nodeParts(draft, sdk)
        : lang === 'python'
          ? pythonParts(draft, sdk)
          : goParts(draft, sdk)
  const colors = useLineColors(lineText(parts), lang)
  let offset = 0
  const starts = parts.map((part) => {
    const start = offset
    offset += part.text.length
    return start
  })
  const copy = () => {
    void navigator.clipboard
      .writeText(lineText(parts))
      .then(() => toast.success(lang === 'cli' ? 'Command copied' : 'Code copied'))
      .catch(() => toast.error('Copying did not work. Select the line and copy it by hand.'))
  }

  const change = (next: DraftSearch) => setSearch({ ...draftSearch(draft), ...next })
  const spec = { cpu: draft.cpu, memoryMb: draft.memoryMb }
  const size = limits.sizes.find((item) => item.cpu === draft.cpu && item.memoryMb === draft.memoryMb)
  const diskMb = size?.diskMb ?? template?.diskMb
  const network = networkWords(draft.network)
  const includes = templateIncludes(draft.template)
  // An example only: the start page picks the real name when it opens.
  const exampleName = useMemo(() => draftName([]), [])

  const token = (field: DraftField, text: ReactNode) => {
    switch (field) {
      case 'template':
        return (
          <Token
            name="Image"
            text={text}
            value={draft.template}
            onChange={(value) => change({ template: value })}
            choices={options.templates.map((item) => ({ value: item.slug, label: item.name, meta: templateIncludes(item.slug) }))}
          />
        )
      case 'size':
        return (
          <Token
            name="Size"
            text={text}
            value={size?.id ?? ''}
            onChange={(value) => {
              const picked = limits.sizes.find((item) => item.id === value)
              if (picked) change({ cpu: picked.cpu, memory: picked.memoryMb })
            }}
            choices={limits.sizes.map((item) => ({ value: item.id, label: item.id, meta: specWords(item) }))}
          />
        )
      case 'cpu':
        return (
          <Token
            name="CPU"
            text={text}
            value={String(draft.cpu)}
            onChange={(value) => change({ cpu: Number(value) })}
            choices={cpuChoices(limits).map((cpu) => ({ value: String(cpu), label: `${cpu} vCPU` }))}
          />
        )
      case 'memory':
        return (
          <Token
            name="Memory"
            text={text}
            value={String(draft.memoryMb)}
            onChange={(value) => change({ memory: Number(value) })}
            choices={memoryChoices(limits).map((mb) => ({ value: String(mb), label: memoryWords(mb) }))}
          />
        )
      default:
        return (
          <Token
            name="Network"
            text={text}
            value={draft.network}
            onChange={(value) => change({ network: value })}
            choices={[
              { value: 'allow', label: networkWords('allow').title, meta: 'allow' },
              { value: 'deny', label: networkWords('deny').title, meta: 'deny' },
            ]}
          />
        )
    }
  }

  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <div className="max-w-[58rem] px-6 py-10 sm:px-14 sm:py-16">
        <h1 className="font-head text-2xl font-semibold tracking-tight text-brand-main-50">Start a sandbox</h1>
        <p className="mt-2 max-w-[34rem] text-base leading-7 text-brand-main-400">
          A private Linux machine with its own files, network rules and shells that keep running when you close the tab.
          Change any underlined value, then start it here or run the same line anywhere.
        </p>

        <div className="mt-8 rounded-lg border border-[var(--es-edge-strong)] bg-[var(--es-control-bg)]">
          <div className="flex items-center justify-between gap-2 border-b border-[var(--es-edge)] px-2 py-1.5">
            <Tabs value={lang} onValueChange={(value) => setLang(value as LineLang)}>
              <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                {LANGS.map((item) => (
                  <TabsTrigger key={item.value} className={SEGMENTED_TRIGGER_CLASS} value={item.value}>
                    {item.label}
                  </TabsTrigger>
                ))}
              </SlidingTabsList>
            </Tabs>
            <QuietIconButton label={lang === 'cli' ? 'Copy command' : 'Copy code'} icon={<Copy aria-hidden className="size-3.5" />} onClick={copy} />
          </div>
          {/* The command wraps so every value stays in reach; the code keeps its own lines. */}
          <div
            className={cn(
              'px-5 py-5 font-mono text-[15px] leading-7 text-brand-main-100',
              lang === 'cli' ? 'whitespace-pre-wrap break-words' : 'overflow-x-auto whitespace-pre [tab-size:4]',
            )}
          >
            {lang === 'cli' && <span aria-hidden className="mr-2 select-none text-brand-main-450">$</span>}
            {parts.map((part, index) => {
              const text = painted(part.text, starts[index], colors)
              return <span key={index}>{part.field ? token(part.field, text) : text}</span>
            })}
          </div>
        </div>

        <p className="mt-4 text-sm text-brand-main-400">
          <b className="font-medium text-brand-main-100">{template?.name ?? draft.template}</b>
          {includes && ` with ${includes}`}.{' '}
          {size ? (
            <>
              <b className="font-medium text-brand-main-100">{`${size.id.charAt(0).toUpperCase()}${size.id.slice(1)}:`}</b>{' '}
              {specWords({ ...spec, diskMb }, true)}.
            </>
          ) : (
            <>
              <b className="font-medium text-brand-main-100">{specWords(spec, true)}</b>
              {diskMb ? `, ${memoryWords(diskMb)} disk` : ''}.
            </>
          )}{' '}
          <b className="font-medium text-brand-main-100">{network.title}.</b>{' '}
          Named for you, like <span className="font-mono text-brand-main-200">{exampleName}</span>.
        </p>

        <div className={cn('mt-6 flex flex-wrap items-center gap-2', permissionsLoading && 'invisible')}>
          {canCreate ? (
            <Button onClick={() => void navigate({ to: '/deployments/sandboxes/start', search: draftSearch(draft) })} disabled={!options.ready}>
              <Play aria-hidden className="size-3.5" />
              Start here
            </Button>
          ) : (
            <span className="text-sm text-brand-main-400">
              Your role here can look at sandboxes but not start one. An owner or admin of this organization can.
            </span>
          )}
          <Button variant="transparent" className="text-brand-main-300" onClick={copy}>
            <Copy aria-hidden className="size-3.5" />
            Copy
          </Button>
          {canCreate && (
            <Button
              variant="transparent"
              className="text-brand-main-400"
              title="A custom image, a git repository, environment variables or host rules"
              onClick={() => void navigate({ to: '/deployments/sandboxes/new', search: { advanced: true } })}
            >
              More options
            </Button>
          )}
        </div>

        <dl className="mt-12 grid gap-x-12 gap-y-5 border-t border-[var(--es-edge)] pt-7 sm:grid-cols-2">
          <After term="Shell">Opens on this page. Close the tab and it keeps running; come back and it resumes.</After>
          <After term="Files">
            <Mono>/workspace</Mono> is kept when it stops and comes back when it starts.
          </After>
          <After term="Stops">
            After {idleWords(DRAFT_AUTO_STOP_MINUTES)} idle, your plan's default. Start it again from here or the CLI.
          </After>
          <After term="SSH">
            <Mono>{`evs sandbox ssh ${exampleName}`}</Mono> from your own terminal.
          </After>
        </dl>

        <AgentsLine />
      </div>
    </div>
  )
}
