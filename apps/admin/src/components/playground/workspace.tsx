import { OpenWorkbench } from '@/components/evaluations/workbench/open-workbench'
import { usesRowInput } from '@/lib/evaluation-template'
import { useEffect, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import {
  ArrowUp,
  Braces,
  Check,
  FileText,
  ListFilter,
  MessageSquare,
  Play,
  RotateCcw,
  Save,
  Square,
  Table2,
  X,
} from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import { useCreatePlayground } from '@/hooks/evaluations/use-playgrounds'
import {
  newId,
  usePlaygroundStore,
  serializePlaygroundConfig,
  type PlaygroundVariant,
} from '@/stores/playground-store'
import {
  useAnyGridRunning,
  useAnyRunning,
  usePlaygroundMetadata,
  usePlaygroundRunStore,
  taskReadinessError,
  taskVariables,
  datasetTask,
  type CellState,
} from '@/stores/playground-run-store'
import type { Playground } from '@/server/playgrounds'
import { usePlaygroundDocument } from './use-playground-document'
import {
  ModelBar,
  PromptSettings,
  letter,
  shortName,
  taskName,
} from './task-editor'
import {
  additionalComparisons,
  caseFromReply,
  commonDraft,
  draftMessage,
  withDraft,
  followUp,
} from './conversation'
import { Library } from './library'
import { Turn } from './sample-result'
import { ScorerPicker } from './scorer-picker'
import { ExperimentsButton } from './experiments-button'
import { RunGrid } from './run-grid'

export function PlaygroundDocument({
  doc,
  search,
}: {
  doc?: Playground
  search: Parameters<typeof usePlaygroundDocument>[1] & { fromTrace?: string }
}) {
  const { ready, status, retry } = usePlaygroundDocument(doc, search)
  return ready ? (
    <Workspace status={status} retry={retry} fromTrace={search.fromTrace} />
  ) : null
}

const examples = [
  {
    title: 'Summarize',
    icon: FileText,
    text: 'Summarize this product update in one sentence for a customer.\n\nExports now finish in 30 seconds instead of two minutes. You can also export as CSV.',
  },
  {
    title: 'Extract JSON',
    icon: Braces,
    text: 'Extract the order number, item and quantity as JSON.\n\nOrder 2084 includes three sketchbooks and a set of pencils.',
  },
  {
    title: 'Classify tickets',
    icon: ListFilter,
    text: 'Classify this ticket as Billing, Account or Other. Reply with just the label.\n\n{{input}}',
    input: 'I have two charges for the same subscription.',
  },
]
function updateDraft(value: string, id?: string) {
  usePlaygroundStore.setState((s) => ({
    variants: s.variants.map((v) =>
      !id || v.id === id ? withDraft(v, value) : v,
    ),
  }))
}

function Setup({ status, retry }: { status: string; retry: () => void }) {
  const { playgroundId, playgroundName, setPlaygroundName } =
    usePlaygroundStore()
  const create = useCreatePlayground()
  const [saving, setSaving] = useState(false)
  const [name, setName] = useState('')
  const save = async () => {
    if (!name?.trim()) return
    try {
      const saved = await create.mutateAsync({
        name: name.trim(),
        config: serializePlaygroundConfig(),
      })
      if (!saved?.id) throw new Error()
      setSaving(false)
      toast.success('Setup saved. Open it from Saved to edit it.')
    } catch {
      toast.error('Could not save setup')
    }
  }
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1">
      {playgroundId ? (
        <>
          <input
            aria-label="Playground name"
            className="w-36 min-w-0 rounded bg-transparent px-2 py-1 text-sm font-medium outline-none focus:ring-1 focus:ring-brand-secondary-500"
            value={playgroundName ?? ''}
            placeholder="Untitled playground"
            onChange={(e) => setPlaygroundName(e.target.value)}
          />
          {status === 'Save failed' ? (
            <Button size="xs" variant="outline" onClick={retry}>
              Save failed · Retry
            </Button>
          ) : (
            <span
              role="status"
              className="flex items-center gap-1 text-xs text-brand-main-100"
            >
              {status === 'Saved' && <Check className="size-3" />}
              {status}
            </span>
          )}
          <Link
            to="/evaluations/playgrounds"
            className="px-2 text-xs text-brand-main-100 hover:text-brand-main-50"
          >
            Scratch
          </Link>
        </>
      ) : (
        <ui.Popover
          open={saving}
          onOpenChange={(v) => {
            if (v)
              setName(
                commonDraft(usePlaygroundStore.getState().variants)
                  ?.split('\n')[0]
                  .slice(0, 48) || 'Untitled playground',
              )
            setSaving(v)
          }}
        >
          <ui.PopoverTrigger asChild>
            <Button size="sm" variant="transparent">
              <Save className="size-3.5" />
              Save setup
            </Button>
          </ui.PopoverTrigger>
          <ui.PopoverContent align="end" className="w-[min(340px,90vw)] p-4">
            <form
              className="grid gap-3"
              onSubmit={(e) => {
                e.preventDefault()
                void save()
              }}
            >
              <label className="grid gap-2 text-sm font-medium">
                Setup name
                <ui.Input
                  value={name}
                  onFocus={(e) => e.target.select()}
                  onChange={(e) => setName(e.target.value)}
                />
              </label>
              <p className="text-xs leading-5 text-brand-main-100">
                Save a copy of the models, prompts, scorers and cases. Replies
                and follow-ups stay in this chat.
              </p>
              <Button type="submit" disabled={!name.trim() || create.isPending}>
                {create.isPending ? 'Saving…' : 'Save copy'}
              </Button>
            </form>
          </ui.PopoverContent>
        </ui.Popover>
      )}
      <Library current={playgroundId} />
    </div>
  )
}

function Workspace({
  status,
  retry,
  fromTrace,
}: {
  status: string
  retry: () => void
  fromTrace?: string
}) {
  const { variants, rows, sample, setSample, scorerConfigIds, playgroundId } =
    usePlaygroundStore()
  const [cases, setCases] = useState(
    !fromTrace && !!playgroundId && !!rows.length,
  )
  const [history, setHistory] = useState<
    { results: CellState[]; selected?: CellState | null }[]
  >([])
  const [chosen, choose] = useState<CellState | null>()
  const [draft, setDraft] = useState('')
  const [edit, setEdit] = useState(false)
  const runs = usePlaygroundRunStore((s) => s.runs)
  const results = Object.values(runs)
  const metadata = usePlaygroundMetadata()
  const runningSample = useAnyRunning()
  const runningGrid = useAnyGridRunning()
  const busy = runningSample || runningGrid
  const started = results.length > 0
  const compose = cases || !started || edit
  const shared = commonDraft(variants)
  const parent =
    chosen === undefined &&
    results.length === 1 &&
    results[0].status === 'done' &&
    results[0].text
      ? results[0]
      : chosen
  const additions =
    !edit && !cases && !busy ? additionalComparisons(variants, results) : []
  const compareLast = () => {
    const request = results[0]?.request
    if (!request || !additions.length || busy) return
    choose(undefined)
    follow.current = true
    void usePlaygroundRunStore
      .getState()
      .runSample(additions, metadata, request.row, request.scorerConfigIds)
  }
  const candidate =
    parent && !edit && !busy
      ? caseFromReply(parent, variants, !!rows.length)
      : undefined
  const addCase = () => {
    if (!candidate) return
    const { variants: templates, input, expected } = candidate
    if (
      templates &&
      !window.confirm(
        'Use this prompt as the first test input and the selected response as the expected output? The prompt will become {{input}} with this message as the sample.',
      )
    )
      return
    usePlaygroundStore.setState({
      rows: [...rows, { id: newId(), input, expected }],
      ...(templates
        ? { variants: templates, sample: { ...sample, input } }
        : {}),
    })
    setCases(true)
  }
  const scroll = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const field = useRef<HTMLTextAreaElement>(null)
  const prepared = cases
    ? variants.map(datasetTask)
    : compose
      ? variants
      : variants.map((v) =>
          parent ? followUp(v, parent, draft, sample) : withDraft(v, draft),
        )
  const variables = new Set(prepared.flatMap((v) => [...taskVariables(v)]))
  const namedInput = Array.from(variables).some(
    (name) => name !== 'input' && usesRowInput(name),
  )
  if (namedInput) variables.add('input')
  const problem = prepared
    .map((v, i) => {
      const issue = taskReadinessError(v, cases ? undefined : sample)
      return issue && (variants.length > 1 ? letter(i) + ' · ' : '') + issue
    })
    .find(Boolean)
  const blocked = problem || (cases ? !rows.length : !compose && !draft.trim())
  useEffect(() => {
    const panel = scroll.current
    if (panel && follow.current) panel.scrollTop = panel.scrollHeight
  }, [runs, cases])
  const dispatch = (tasks: PlaygroundVariant[]) => {
    if (busy) return
    const runner = usePlaygroundRunStore.getState()
    if (started)
      setHistory((h) => [...h, { results, selected: edit ? null : parent }])
    runner.clear()
    follow.current = true
    choose(undefined)
    setEdit(false)
    setDraft('')
    void runner.runSample(tasks, metadata)
  }
  const send = () => {
    if (busy || blocked) return
    if (cases) void usePlaygroundRunStore.getState().runGrid(metadata)
    else dispatch(prepared)
  }
  useEffect(() => {
    const shortcut = (e: KeyboardEvent) => {
      if (
        e.defaultPrevented ||
        e.repeat ||
        e.isComposing ||
        e.key !== 'Enter' ||
        !(e.metaKey || e.ctrlKey)
      )
        return
      if (
        document.querySelector(
          '[role="dialog"]:not([data-state="closed"]),[role="menu"]:not([data-state="closed"]),[data-row-detail]',
        )
      )
        return
      e.preventDefault()
      send()
    }
    window.addEventListener('keydown', shortcut)
    return () => window.removeEventListener('keydown', shortcut)
  }, [send])
  const clear = () => {
    if (
      !window.confirm(
        'Clear chat responses and follow-ups? Your setup and test cases will stay.',
      )
    )
      return
    usePlaygroundRunStore.getState().clear()
    setHistory([])
    setEdit(false)
    choose(undefined)
    setDraft('')
  }
  const input = (
    value: string,
    onChange: (value: string) => void,
    label: string,
    first = true,
  ) => (
    <textarea
      ref={first ? field : undefined}
      rows={cases ? 2 : started ? 2 : 4}
      className={
        'block max-h-48 w-full resize-y bg-transparent px-4 py-3 text-[15px] leading-6 text-brand-main-50 outline-none placeholder:text-brand-main-200 [field-sizing:content] ' +
        (welcome ? 'min-h-28' : 'min-h-12')
      }
      aria-label={label === 'Message' ? 'Message' : 'Prompt'}
      value={value}
      placeholder={
        cases
          ? 'Optional instructions for each test case…'
          : compose
            ? 'Write a prompt…'
            : parent
              ? 'Ask a follow-up…'
              : 'Send a new prompt…'
      }
      onChange={(e) => onChange(e.target.value)}
      onKeyDown={(e) => {
        if (
          !cases &&
          e.key === 'Enter' &&
          !e.shiftKey &&
          !e.nativeEvent.isComposing
        ) {
          e.preventDefault()
          if (!e.repeat) send()
        }
      }}
    />
  )
  const welcome = !started && !cases
  const compare = variants.length > 1
  const submit = busy ? (
    <Button
      onClick={() =>
        runningGrid
          ? usePlaygroundRunStore.getState().stopGrid()
          : usePlaygroundRunStore.getState().stopAll()
      }
      size="sm"
    >
      <Square className="size-3 fill-current" />
      Stop
    </Button>
  ) : (
    <Button
      size="sm"
      className="gap-1.5 rounded-lg px-3"
      disabled={!!blocked}
      title="⌘ / Ctrl + Enter"
      onClick={send}
    >
      {cases ? (
        <>
          <Play className="size-3 fill-current" />
          Run all{rows.length > 0 ? ' · ' + rows.length * variants.length : ''}
        </>
      ) : (
        <>
          {compare ? 'Send to ' + variants.length : 'Send'}
          <ArrowUp className="size-4" />
        </>
      )}
    </Button>
  )
  return (
    <div className="@container max-md:h-[calc(100dvh-2.5rem)] flex h-full min-h-0 w-full flex-col overflow-hidden bg-brand-main-950 text-brand-main-50">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-brand-main-700 px-3 py-2 @xl:px-5">
        <div className="flex items-center gap-1 rounded-lg bg-brand-main-900 p-1 text-xs font-medium">
          {[false, true].map((c) => (
            <button
              key={String(c)}
              disabled={busy}
              aria-pressed={cases === c}
              onClick={() => {
                setCases(c)
                follow.current = true
              }}
              className={
                'inline-flex items-center gap-2 rounded-md px-3 py-1.5 ' +
                (cases === c
                  ? 'bg-brand-main-700 shadow-sm'
                  : 'text-brand-main-100 hover:text-brand-main-50')
              }
            >
              {c ? (
                <>
                  <Table2 className="size-3.5" />
                  Test cases{rows.length ? ' (' + rows.length + ')' : ''}
                </>
              ) : (
                <>
                  <MessageSquare className="size-3.5" />
                  Chat
                </>
              )}
            </button>
          ))}
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-1">
          <OpenWorkbench disabled={busy} />
          {!cases && !busy && <ExperimentsButton tasks={prepared} />}
          <Setup status={status} retry={retry} />
        </div>
      </header>
      {started && !cases && (
        <div
          ref={scroll}
          onScroll={(e) => {
            const p = e.currentTarget
            follow.current = p.scrollHeight - p.scrollTop - p.clientHeight < 72
          }}
          className="min-h-20 flex-1 overflow-y-auto"
        >
          <div
            className={
              'mx-auto space-y-10 px-5 py-8 ' +
              (compare ||
              history.some((h) => h.results.length > 1) ||
              results.length > 1
                ? 'max-w-[1400px]'
                : 'max-w-3xl')
            }
          >
            {history.map((h, i) => (
              <Turn key={i} {...h} fromTrace={fromTrace} />
            ))}
            <Turn
              key={history.length}
              results={results}
              fromTrace={fromTrace}
              selected={parent}
              onChoose={
                busy || edit
                  ? undefined
                  : (r) => {
                      choose(r)
                      field.current?.focus()
                    }
              }
              onRetry={
                busy
                  ? undefined
                  : (r) => {
                      if (!r.request) return
                      if (chosen === r) choose(undefined)
                      void usePlaygroundRunStore
                        .getState()
                        .runSample(
                          [r.request.variant],
                          metadata,
                          r.request.row,
                          r.request.scorerConfigIds,
                        )
                    }
              }
            />
          </div>
        </div>
      )}
      <div
        className={
          welcome
            ? 'flex min-h-0 flex-1 flex-col overflow-auto'
            : cases
              ? 'max-h-[45%] shrink-0 overflow-auto border-b border-brand-main-700'
              : 'max-h-[50%] shrink-0 overflow-auto'
        }
      >
        <div
          className={
            'mx-auto w-full px-4 @xl:px-6 ' +
            (cases
              ? 'py-4'
              : welcome
                ? 'my-auto max-w-3xl py-9 @2xl:pb-20'
                : 'max-w-3xl pb-4 pt-2')
          }
        >
          {welcome && (
            <div className="mb-7">
              <h1 className="text-2xl font-medium tracking-tight @xl:text-[28px]">
                {fromTrace
                  ? 'Replay a request'
                  : compare
                    ? 'Compare responses'
                    : 'Try a prompt'}
              </h1>
              <p className="mt-2 text-sm text-brand-main-100">
                {fromTrace
                  ? 'Change the model or messages and compare the new trace with the original.'
                  : compare
                    ? shared === undefined
                      ? 'Edit each prompt separately, then choose which reply to continue.'
                      : 'Send the same message to each model, then choose which reply to continue.'
                    : 'Choose a model to chat with, or add another to compare answers.'}
              </p>
            </div>
          )}
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <ModelBar disabled={busy} />
            {cases
              ? submit
              : started && (
                  <Button
                    variant="transparent"
                    size="xs"
                    onClick={clear}
                    disabled={busy}
                  >
                    <RotateCcw className="size-3" />
                    Clear chat
                  </Button>
                )}
          </div>
          {started && !cases && !busy && (
            <div className="mb-2 flex flex-wrap items-center gap-3 text-xs text-brand-main-100">
              <span className="min-w-0 flex-1 basis-40 truncate">
                {edit
                  ? 'Editing the original prompt'
                  : parent?.request
                    ? 'Continuing with ' +
                      shortName(taskName(parent.request.variant))
                    : results.length > 1
                      ? 'Choose a reply above to continue, or start fresh.'
                      : 'New message'}
              </span>
              {additions.length > 0 && (
                <Button
                  variant="outline"
                  size="xs"
                  title="Run the same messages on newly added models"
                  onClick={compareLast}
                >
                  Compare last prompt
                </Button>
              )}
              {candidate && (
                <button
                  onClick={addCase}
                  className="inline-flex items-center gap-1 hover:text-brand-main-50"
                >
                  <Table2 className="size-3" />
                  Use as test case
                </button>
              )}
              {parent && !edit && (
                <button
                  onClick={() => choose(null)}
                  className="hover:text-brand-main-50"
                >
                  Start fresh
                </button>
              )}
              <button
                className="inline-flex items-center gap-1 text-brand-secondary-300"
                onClick={() => setEdit(!edit)}
              >
                {edit ? (
                  <>
                    <X className="size-3" />
                    Cancel rerun
                  </>
                ) : (
                  'Edit & rerun'
                )}
              </button>
            </div>
          )}
          <div className="overflow-hidden rounded-2xl border border-brand-main-600 bg-brand-main-900 shadow-sm focus-within:border-brand-secondary-500/80">
            {compose
              ? shared !== undefined
                ? input(shared, updateDraft, 'Prompt')
                : variants.map((v, i) => (
                    <div key={v.id} className="border-b border-brand-main-700">
                      <p className="px-4 pt-2 text-xs font-medium text-brand-secondary-300">
                        {letter(i)} · {shortName(taskName(v))}
                      </p>
                      {input(
                        draftMessage(v)?.text ?? '',
                        (t) => updateDraft(t, v.id),
                        'Prompt ' + letter(i),
                        i === 0,
                      )}
                    </div>
                  ))
              : input(draft, setDraft, 'Message')}
            {!cases &&
              (['input', 'expected'] as const).map(
                (key) =>
                  (variables.has(key) ||
                    (key === 'expected' && scorerConfigIds.length > 0)) && (
                    <label
                      key={key}
                      className="mx-4 flex items-center gap-3 border-t border-brand-main-700 py-2 text-xs text-brand-main-100"
                    >
                      {key === 'input'
                        ? namedInput
                          ? 'Sample input (JSON)'
                          : 'Sample input'
                        : 'Expected output'}
                      <textarea
                        rows={1}
                        className="min-w-0 flex-1 resize-y bg-transparent text-sm text-brand-main-50 outline-none"
                        placeholder={
                          variables.has(key) ? 'Required' : 'Optional'
                        }
                        value={sample[key] ?? ''}
                        onChange={(e) => setSample({ [key]: e.target.value })}
                      />
                    </label>
                  ),
              )}
            <div className="flex flex-wrap items-center gap-2 p-2.5">
              <PromptSettings
                onEdit={() => {
                  if (started && !cases) setEdit(true)
                }}
              />
              {!cases && <ScorerPicker />}
              {compose &&
                variants.some((v) =>
                  v.messages
                    .slice(0, draftMessage(v) ? -1 : undefined)
                    .some((m) => m.text.trim()),
                ) && (
                  <span className="text-xs text-brand-secondary-300">
                    Includes prior messages
                  </span>
                )}
              <span className="ml-auto text-xs text-brand-main-100">
                {!busy &&
                problem &&
                problem !== 'Add a prompt message' &&
                (!welcome || shared || compare || problem !== 'Pick a model')
                  ? problem
                  : cases
                    ? 'Each input replaces {{input}} or follows the instructions.'
                    : null}
              </span>
              {!cases && submit}
            </div>
          </div>
          {welcome && shared === '' && (
            <div className="mt-4 flex flex-wrap items-center gap-2 text-xs text-brand-main-100">
              {examples.map((e) => (
                <button
                  key={e.title}
                  onClick={() => {
                    updateDraft(e.text)
                    if (e.input) setSample({ input: e.input })
                    field.current?.focus()
                  }}
                  className="flex items-center gap-2 rounded-full border border-brand-main-700 px-3 py-1.5 hover:border-brand-main-500 hover:text-brand-main-50"
                >
                  <e.icon className="size-3.5" />
                  {e.title}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
      {cases && (
        <div className="min-h-0 flex-1">
          <RunGrid />
        </div>
      )}
    </div>
  )
}
