import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Database, FileText, Gauge, Plus, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { Button, Input, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ModelPicker } from '@/components/providers/model-picker'
import { PageViews } from '@/components/layout/shell/page-views'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import {
  useDataset,
  useDatasetVersions,
} from '@/hooks/evaluations/use-datasets'
import {
  useCreatePrompt,
  useCreatePromptVersion,
  usePrompt,
} from '@/hooks/evaluations/use-prompts'
import { usePermissions } from '@/hooks/auth'
import { replayMask } from '@/lib/replay-privacy'
import type { ScoreConfig } from '@/server/datasets'
import type { EvalRun } from '@/server/evals'
import type { PromptMessageInput } from '@/server/prompts'
import { AnswerDiff } from '../comparison-rows'
import { Picker, Check, fieldClass } from '../definition-fields'
import { countLabel } from '../outcomes'
import {
  changes,
  cleanMessages,
  draftProblem,
  editDraft,
  initialDraft,
  promptSettings,
  sourceName,
  type Draft,
  type Selection,
} from './draft'

type Edit = { draft: Draft; onChange: (draft: Draft) => void }
const muted = 'text-xs leading-5 text-brand-main-300'
const link =
  'whitespace-nowrap text-xs text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const line = 'border-b border-[var(--es-edge)]'
const chip =
  'inline-flex h-7 min-w-0 max-w-full items-center gap-2 rounded-md border border-[var(--es-edge)] bg-[var(--es-hover)] px-2.5 text-xs text-brand-main-100 hover:bg-[var(--es-press)]'
const roleNames = { system: 'System', user: 'User', assistant: 'Assistant' }
const titles = Object.entries(roleNames).map(([id, label]) => ({ id, label }))

export function SaveDraftPrompt({
  source,
  draft,
  onChange,
}: Edit & { source: EvalRun }) {
  const { can } = usePermissions()
  const base = draft.version ?? draft.origin ?? initialDraft(source).version
  const current = usePrompt(base?.id ?? '')
  const prompt = current.data
  const [open, setOpen] = useState(false)
  const [separate, setSeparate] = useState(false)
  const [name, setName] = useState('')
  const [note, setNote] = useState('')
  const create = useCreatePrompt()
  const revise = useCreatePromptVersion()
  const existing =
    !!prompt && !prompt.archivedAt && !separate && can('resource:edit')
  const canCreate = can('resource:create')
  const busy = create.isPending || revise.isPending
  const problem = draftProblem(draft)
  const label = existing
    ? `Save prompt as v${prompt.latestVersion + 1}`
    : 'Save prompt'
  async function save() {
    if (busy || problem) return
    const messages = cleanMessages(draft)
    const options = {
      messages,
      config: promptSettings(draft),
      commitMessage: note.trim(),
    }
    try {
      let version: Draft['version']
      if (existing) {
        const v = (
          await revise.mutateAsync({ ...options, promptId: prompt.id })
        ).version
        if (v)
          version = {
            id: prompt.id,
            name: prompt.name,
            version: v.version,
            versionId: v.id,
          }
      } else {
        const p = (await create.mutateAsync({ ...options, name: name.trim() }))
          .prompt
        if (p)
          version = { id: p.id, name: p.name, version: p.latestVersion || 1 }
      }
      if (!version) throw new Error('The server did not return a saved prompt.')
      onChange({ ...draft, version, origin: version })
      toast.success(`Saved ${version.name} v${version.version}`)
      setOpen(false)
      setSeparate(false)
      setNote('')
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : 'Could not save the prompt.',
      )
    }
  }
  if (!existing && !canCreate) return null
  return (
    <ui.Dialog
      open={open}
      onOpenChange={(v) => {
        if (!busy) {
          setOpen(v)
          if (!v) setSeparate(false)
        }
      }}
    >
      <ui.DialogTrigger asChild>
        <button className={QUIET_BUTTON} disabled={!!base && current.isPending}>
          {label}
        </button>
      </ui.DialogTrigger>
      <ui.DialogContent className="max-w-md" {...replayMask}>
        <ui.DialogHeader>
          <ui.DialogTitle>{label}</ui.DialogTitle>
          <ui.DialogDescription>
            {existing
              ? `Add a version to ${prompt.name}. Earlier versions and production labels stay in place.`
              : 'Save the messages and model settings to your prompt library.'}
          </ui.DialogDescription>
        </ui.DialogHeader>
        {prompt && !prompt.archivedAt && canCreate && can('resource:edit') && (
          <Check checked={separate} onChange={setSeparate}>
            Save as a separate prompt
          </Check>
        )}
        {!existing && (
          <label className="grid gap-1.5 text-[13px]">
            Prompt name
            <Input
              className={fieldClass}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Name this prompt"
            />
          </label>
        )}
        <label className="grid gap-1.5 text-[13px]">
          What changed?
          <Input
            className={fieldClass}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder="Optional note"
          />
        </label>
        {problem && (
          <p role="alert" className="text-xs text-danger">
            {problem}
          </p>
        )}
        <ui.DialogFooter>
          <Button
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={() => setOpen(false)}
          >
            Cancel
          </Button>
          <Button
            size="sm"
            disabled={busy || !!problem || (!existing && !name.trim())}
            onClick={() => void save()}
          >
            {busy ? 'Saving…' : 'Save'}
          </Button>
        </ui.DialogFooter>
      </ui.DialogContent>
    </ui.Dialog>
  )
}

function Settings({ draft: d, onChange }: Edit) {
  const set = (patch: Partial<Draft>) => onChange(editDraft(d, patch))
  return (
    <ui.Popover>
      <ui.PopoverTrigger asChild>
        <button type="button" className={link}>
          Run settings
        </button>
      </ui.PopoverTrigger>
      <ui.PopoverContent
        align="end"
        className="es-floating grid w-[min(320px,92vw)] gap-3 p-4 text-[13px]"
        {...replayMask}
      >
        <h3 className="font-medium text-brand-main-50">Run settings</h3>
        {(
          [
            ['temperature', 'Temperature', 0, 2, 0.1],
            ['topP', 'Top P', 0, 1, 0.05],
            ['maxTokens', 'Max tokens', 1, undefined, 1],
          ] as const
        ).map(([key, label, min, max, step]) => (
          <label className="flex items-center justify-between gap-2" key={key}>
            {label}
            <Input
              type="number"
              className={cn(fieldClass, 'w-28')}
              placeholder="Default"
              min={min}
              max={max}
              step={step}
              value={d[key]}
              onChange={(e) => set({ [key]: e.target.value })}
            />
          </label>
        ))}
        <Check checked={d.json} onChange={(json) => set({ json })}>
          Request JSON output
        </Check>
        <Check
          checked={d.engine !== 'none'}
          onChange={(enabled) => set({ engine: enabled ? 'mustache' : 'none' })}
        >
          Insert dataset values
        </Check>
        <p className={muted}>
          Use <code>{'{{input}}'}</code> for the question and{' '}
          <code>{'{{input.field}}'}</code> for a named field.{' '}
          <code>{'{{context}}'}</code> uses the context field.
        </p>
        {draftProblem(d) && (
          <p role="alert" className="text-xs text-danger">
            {draftProblem(d)}
          </p>
        )}
      </ui.PopoverContent>
    </ui.Popover>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div
      className={cn(
        line,
        'grid grid-cols-[minmax(5rem,31%)_minmax(0,1fr)] gap-2 px-4 py-3',
      )}
    >
      <div className={cn(muted, 'pt-0.5')}>{title}</div>
      <div className="min-w-0 space-y-2">{children}</div>
    </div>
  )
}

export function Editor({
  source,
  draft,
  onChange,
  scorers,
  subset,
  select,
  worse,
  active,
}: Edit & {
  source: EvalRun
  scorers: ScoreConfig[]
  subset: Selection
  select: (next: Selection) => void
  worse: number
  active: boolean
}) {
  const ds = useDataset(source.datasetId)
  const versions = useDatasetVersions(
    source.datasetVersionId ? source.datasetId : '',
  )
  const pinned = versions.data?.find((v) => v.id === source.datasetVersionId)
  const original = initialDraft(source)
  const count = changes(original, draft)
  const [diff, setDiff] = useState(false)
  const [adding, setAdding] = useState(false)
  const update = (patch: Partial<Draft>) => onChange(editDraft(draft, patch))
  const message = (index: number, patch: Partial<PromptMessageInput>) =>
    update({
      messages: draft.messages.map((m, i) =>
        index === i ? { ...m, ...patch } : m,
      ),
    })
  const remaining = scorers.filter((s) => !draft.scorers.includes(s.id))
  const prior = sourceName(source)
  const controls: Array<{ key: Selection; label: string; disabled?: boolean }> =
    [
      ...(worse
        ? [{ key: 'worse' as const, label: `${worse} got worse` }]
        : []),
      ...(source.totalItems > 20 || subset === 'random'
        ? [
            {
              key: 'random' as const,
              label: `${Math.min(20, source.totalItems)} random`,
            },
          ]
        : []),
      { key: 'all', label: `All ${source.totalItems}` },
    ]
  return (
    <div className="min-w-0 overflow-y-auto scrollbar-macos" {...replayMask}>
      <div
        className={cn(
          line,
          'flex min-h-10 flex-wrap items-center gap-2 px-4 py-1.5',
        )}
      >
        <span className="font-medium text-brand-main-50">Draft</span>
        <span className={muted}>against</span>
        <Link
          to="/evaluations/runs/$runId"
          params={{ runId: source.id }}
          className={cn(chip, 'max-w-[42%]')}
        >
          <FileText className="size-3 shrink-0" />
          <span className="truncate">{prior}</span>
        </Link>
        <div className="ml-auto max-w-[45%]">
          <ModelPicker
            value={draft.model}
            onChange={(model) => update({ model })}
            placeholder="Choose model"
            variant="chip"
            className={cn(chip, 'max-w-full')}
          />
        </div>
      </div>
      {draft.messages.map((m, index) => (
        <section key={index} className={cn(line, 'group px-4 pb-3 pt-2')}>
          <div className="mb-1 flex min-h-5 items-center justify-between gap-2">
            <Picker
              value={m.role}
              onChange={(role) =>
                message(index, { role: role as PromptMessageInput['role'] })
              }
              className="h-6 min-w-0 gap-1 border-none px-0 text-xs text-brand-main-300 [&_svg]:size-3"
              options={titles}
              placeholder={`Message ${index + 1} role`}
            />
            <div className="flex items-center gap-2">
              {index === draft.messages.length - 1 && (
                <button
                  type="button"
                  className={cn(
                    muted,
                    'inline-flex items-center gap-1 hover:text-brand-main-50',
                  )}
                  onClick={() =>
                    update({
                      messages: [
                        ...draft.messages,
                        {
                          role: m.role === 'user' ? 'assistant' : 'user',
                          content: '',
                        },
                      ],
                    })
                  }
                >
                  <Plus className="size-3" />
                  Message
                </button>
              )}
              {draft.messages.length > 1 && (
                <button
                  type="button"
                  className="p-0.5 text-brand-main-400 hover:text-brand-main-50"
                  onClick={() =>
                    update({
                      messages: draft.messages.filter((_, i) => i !== index),
                    })
                  }
                >
                  <span className="sr-only">Remove message {index + 1}</span>
                  <X className="size-3.5" />
                </button>
              )}
            </div>
          </div>
          {diff ? (
            <div className="whitespace-pre-wrap break-words font-mono text-[12px] leading-[1.75]">
              <AnswerDiff
                a={original.messages[index]?.content ?? ''}
                b={m.content}
              />
            </div>
          ) : (
            <label>
              <span className="sr-only">
                {roleNames[m.role]} message {index + 1}
              </span>
              <textarea
                spellCheck={false}
                rows={1}
                className="block max-h-80 min-h-11 w-full resize-y rounded-sm bg-transparent font-mono text-xs leading-[1.75] text-brand-main-100 outline-none [field-sizing:content] placeholder:text-brand-main-400 focus-visible:ring-1 focus-visible:ring-[var(--es-focus)]"
                placeholder={
                  m.role === 'system'
                    ? 'Set instructions for the model…'
                    : m.role === 'user'
                      ? '{{input}}'
                      : 'Add an example answer…'
                }
                value={m.content}
                onChange={(e) => message(index, { content: e.target.value })}
              />
            </label>
          )}
        </section>
      ))}
      <div
        className={cn(
          line,
          muted,
          'flex flex-wrap items-center gap-x-2 gap-y-1 px-4 py-2',
        )}
      >
        {count || diff ? (
          <button type="button" className={link} onClick={() => setDiff(!diff)}>
            {diff ? 'Edit messages' : countLabel(count, 'change')}
          </button>
        ) : (
          <span>Original settings</span>
        )}
        <span>·</span>
        <span>Temperature {draft.temperature || 'default'}</span>
        {draft.maxTokens && (
          <>
            <span>·</span>
            <span>Up to {draft.maxTokens} tokens</span>
          </>
        )}
        <span className="ml-auto">
          <Settings draft={draft} onChange={onChange} />
        </span>
      </div>
      <Section title="On rows from">
        <Link
          className={chip}
          to="/evaluations/datasets/$datasetId"
          params={{ datasetId: source.datasetId }}
          search={{ version: source.datasetVersionId || undefined }}
        >
          <Database className="size-3 shrink-0" />
          <span className="truncate">
            {ds.data?.name || 'Source dataset'}
            {pinned
              ? ` v${pinned.versionNumber}`
              : source.datasetVersionId
                ? ' · pinned'
                : ' · captured'}
          </span>
        </Link>
        <div
          className={cn(
            'flex max-w-full overflow-auto scrollbar-hide',
            active && 'pointer-events-none opacity-60',
          )}
          inert={active}
        >
          <PageViews
            label="Examples to run"
            tabs={controls}
            value={subset}
            onChange={select}
          />
        </div>
        {subset === 'random' && (
          <button
            type="button"
            disabled={active}
            onClick={() => select('random')}
            className={link}
          >
            Pick another sample
          </button>
        )}
      </Section>
      <Section title="Graded by">
        <div className="flex flex-wrap items-center gap-1.5">
          {draft.scorers.map((id) => {
            const cfg = scorers.find((s) => s.id === id)
            return (
              <span
                className={cn(chip, 'h-6 gap-1 px-1.5', !cfg && 'text-danger')}
                key={id}
              >
                <Gauge className="size-3 shrink-0" />
                <span className="truncate">
                  {cfg?.name ?? 'Unavailable scorer'}
                </span>
                <button
                  onClick={() =>
                    onChange({
                      ...draft,
                      scorers: draft.scorers.filter((v) => v !== id),
                    })
                  }
                  type="button"
                  className="p-0.5 text-brand-main-400 hover:text-brand-main-50"
                >
                  <span className="sr-only">
                    Remove {cfg?.name ?? 'unavailable scorer'}
                  </span>
                  <X className="size-3" />
                </button>
              </span>
            )
          })}
          <ui.Popover open={adding} onOpenChange={setAdding}>
            <ui.PopoverTrigger asChild>
              <button className={QUIET_BUTTON} type="button">
                <Plus />
                Add
              </button>
            </ui.PopoverTrigger>
            <ui.PopoverContent className="es-floating max-h-72 w-60 overflow-y-auto p-1.5 scrollbar-macos">
              {remaining.map((s) => (
                <button
                  type="button"
                  key={s.id}
                  className={cn(QUIET_BUTTON, 'w-full justify-start')}
                  onClick={() => {
                    onChange({ ...draft, scorers: [...draft.scorers, s.id] })
                    setAdding(false)
                  }}
                >
                  <span className="truncate">{s.name}</span>
                </button>
              ))}
              <Link
                to="/evaluations/score-configs/new"
                className={QUIET_BUTTON}
                target="_blank"
                rel="noopener noreferrer"
              >
                <Plus />
                Create scorer
              </Link>
            </ui.PopoverContent>
          </ui.Popover>
        </div>
      </Section>
      <Section title="By hand">
        <p className={muted}>
          Open a completed answer to grade it here or send it to a reviewer.
          Grades also appear in Review.
        </p>
      </Section>
    </div>
  )
}
