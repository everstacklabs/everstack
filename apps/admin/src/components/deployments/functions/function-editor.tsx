/**
 * The create and edit form, drawn in place inside the open row. Inputs are
 * rows (name, type, required, description) for every kind, with "Edit as
 * JSON Schema" for what rows cannot say; one time limit; memory only for
 * code. Header values already stored are never put in a field: they show
 * masked, and "Replace" takes a new value.
 */
import type { ReactNode } from 'react'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import type { Function } from '@/server/functions'
import { BENCH_LINK, BenchRow, Segmented } from './function-bits'
import { CodeInput } from './function-code'
import { CODE_STARTERS, type FunctionDraft, type HeaderDraft } from './function-draft'
import {
  INPUT_TYPES,
  KIND_LABEL,
  NETWORK_MODES,
  RUNTIMES,
  maskHeader,
  parseSchemaText,
  rowsToSchema,
  runtimeOption,
  schemaToRows,
  type FunctionKind,
  type InputRow,
  type InputType,
} from './function-model'

const { Input, Textarea, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Checkbox } = ui

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']

function Help({ children }: { children: ReactNode }) {
  return <p className="mt-1.5 text-xs text-brand-main-400">{children}</p>
}

function HeaderRows({ headers, onChange }: { headers: HeaderDraft[]; onChange: (headers: HeaderDraft[]) => void }) {
  const [replacing, setReplacing] = useState<Set<number>>(new Set())
  const set = (i: number, patch: Partial<HeaderDraft>) => onChange(headers.map((h, j) => (j === i ? { ...h, ...patch } : h)))
  return (
    <div className="space-y-2">
      {headers.map((h, i) => {
        const showInput = !h.stored || replacing.has(i)
        return (
          <div key={i} className="flex flex-wrap items-center gap-2" {...replayMask}>
            <Input
              aria-label="Header name"
              value={h.key}
              onChange={(e) => set(i, { key: e.target.value })}
              placeholder="Authorization"
              className="h-8 w-44 font-mono text-[13px]"
            />
            {showInput ? (
              <Input
                aria-label="Header value"
                type="password"
                autoComplete="off"
                value={h.value}
                onChange={(e) => set(i, { value: e.target.value })}
                placeholder={h.stored ? 'New value' : 'Value'}
                className="h-8 min-w-40 flex-1 font-mono text-[13px]"
              />
            ) : (
              <span className="flex min-w-40 flex-1 items-center gap-3 font-mono text-[13px] text-brand-main-200">
                {maskHeader(h.stored ?? '')}
                <button type="button" className={BENCH_LINK} onClick={() => setReplacing((s) => new Set(s).add(i))}>
                  Replace
                </button>
              </span>
            )}
            <button
              type="button"
              aria-label="Remove header"
              onClick={() => onChange(headers.filter((_, j) => j !== i))}
              className="inline-grid size-7 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
            >
              <Iconify.Icon icon="lucide:x" className="size-3.5" />
            </button>
          </div>
        )
      })}
      <button type="button" className={BENCH_LINK} onClick={() => onChange([...headers, { key: '', value: '' }])}>
        Add a header
      </button>
      {headers.length > 0 && (
        <Help>Values are stored as you enter them and shown here masked. Anyone who can edit functions through the API can read them.</Help>
      )}
    </div>
  )
}

function InputRows({ rows, onChange }: { rows: InputRow[]; onChange: (rows: InputRow[]) => void }) {
  const set = (i: number, patch: Partial<InputRow>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  if (rows.length === 0) return <p className="text-xs text-brand-main-400">No inputs. The model calls it with nothing.</p>
  return (
    <div className="space-y-2">
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-[minmax(0,9rem)_6.5rem_auto_minmax(0,1fr)_auto] items-center gap-2 @max-[30rem]/field:grid-cols-[minmax(0,1fr)_6.5rem_auto]" {...replayMask}>
          <Input aria-label="Input name" value={r.name} onChange={(e) => set(i, { name: e.target.value })} placeholder="name" className="h-8 font-mono text-[13px]" />
          <Select value={r.type} onValueChange={(v) => set(i, { type: v as InputType })}>
            <SelectTrigger aria-label="Input type" className="h-8 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {INPUT_TYPES.map((t) => (
                <SelectItem key={t} value={t} className="text-xs">
                  {t}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <label className="flex items-center gap-1.5 text-xs text-brand-main-300">
            <Checkbox checked={r.required} onCheckedChange={(on) => set(i, { required: on === true })} />
            required
          </label>
          <Input
            aria-label="Input description"
            value={r.description}
            onChange={(e) => set(i, { description: e.target.value })}
            placeholder="What it is, for the model"
            className="h-8 text-[13px] @max-[30rem]/field:col-span-2"
          />
          <button
            type="button"
            aria-label="Remove input"
            onClick={() => onChange(rows.filter((_, j) => j !== i))}
            className="inline-grid size-7 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
          >
            <Iconify.Icon icon="lucide:x" className="size-3.5" />
          </button>
        </div>
      ))}
    </div>
  )
}

export function DraftForm({
  draft,
  onChange,
  creating,
  fn,
  codeAvailable,
  renameNote,
}: {
  draft: FunctionDraft
  onChange: (draft: FunctionDraft) => void
  creating: boolean
  /** The stored function, when editing. */
  fn?: Function
  codeAvailable: boolean
  /** Said under the name when a rename would detach agents. */
  renameNote?: ReactNode
}) {
  const set = (patch: Partial<FunctionDraft>) => onChange({ ...draft, ...patch })
  const [schemaError, setSchemaError] = useState<string | null>(null)
  const proxy = draft.kind === 'api'
  const runtime = runtimeOption(draft.runtime)

  const toJson = () => {
    setSchemaError(null)
    set({ schemaText: JSON.stringify(rowsToSchema(draft.inputs), null, 2) })
  }
  const toRows = () => {
    const parsed = parseSchemaText(draft.schemaText ?? '')
    if (!parsed.ok) return setSchemaError(parsed.error)
    const rows = schemaToRows(parsed.schema)
    if (!rows) return setSchemaError('This schema says more than rows can show (nested inputs, enums or defaults), so it stays as JSON.')
    setSchemaError(null)
    set({ inputs: rows, schemaText: null })
  }

  const kinds: { value: FunctionKind; label: string; icon: ReactNode; disabled?: boolean }[] = [
    { value: 'url', label: KIND_LABEL.url, icon: <Iconify.Icon icon="lucide:link" /> },
    { value: 'code', label: KIND_LABEL.code, icon: <Iconify.Icon icon="lucide:code" />, disabled: !codeAvailable },
  ]

  return (
    <div>
      <BenchRow label="Name">
        <Input
          aria-label="Name"
          value={draft.name}
          onChange={(e) => set({ name: e.target.value })}
          placeholder="normalize_address"
          autoFocus={creating}
          className="h-8 max-w-80 font-mono text-[13px]"
          {...replayMask}
        />
        <Help>Agents call it by this name. Letters, numbers, underscores and hyphens.</Help>
        {renameNote}
      </BenchRow>

      <BenchRow label="When to use it">
        <Textarea
          aria-label="When to use it"
          value={draft.description}
          onChange={(e) => set({ description: e.target.value })}
          placeholder="Clean up a postal address and return its parts. Use it before saving an address."
          className="min-h-14 text-[13px]"
        />
        <Help>The model reads this to decide when to call the function.</Help>
      </BenchRow>

      <BenchRow label="What it does">
        {creating ? (
          <div className="space-y-1.5">
            <Segmented label="Kind" value={draft.kind} options={kinds} onChange={(kind) => set({ kind })} />
            {!codeAvailable && (
              <p className="text-xs text-brand-main-400">
                <span className="text-[var(--es-warn)]">Run code is not available yet.</span> Code runs in a sandbox, and this instance has no sandbox backend set up.
              </p>
            )}
          </div>
        ) : (
          <p className="text-xs text-brand-main-400">{KIND_LABEL[draft.kind]}</p>
        )}

        {proxy && fn?.proxy && (
          <div className="mt-2 space-y-1">
            <p className="font-mono text-[13px] text-brand-main-100" {...replayMask}>
              <span className="mr-2 text-xs text-brand-main-400">{fn.proxy.method}</span>
              {fn.proxy.baseUrl}
              {fn.proxy.path}
            </p>
            <Help>The target and its mappings are set through the API or the CLI. Here you can change the name and description.</Help>
          </div>
        )}

        {draft.kind === 'url' && (
          <div className="mt-3 space-y-3">
            <div className="flex flex-wrap gap-2">
              <Select value={draft.method} onValueChange={(method) => set({ method })}>
                <SelectTrigger aria-label="Method" className="h-8 w-24 font-mono text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {METHODS.map((m) => (
                    <SelectItem key={m} value={m} className="font-mono text-xs">
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Input
                aria-label="URL"
                value={draft.url}
                onChange={(e) => set({ url: e.target.value })}
                placeholder="https://api.example.com/customers"
                className="h-8 min-w-0 flex-[1_1_14rem] font-mono text-[13px]"
                {...replayMask}
              />
            </div>
            <Help>The agent's inputs are sent to this URL, and its reply is what the agent gets back.</Help>
            <HeaderRows headers={draft.headers} onChange={(headers) => set({ headers })} />
          </div>
        )}

        {draft.kind === 'code' && (
          <div className="mt-3 space-y-3">
            <div className="flex flex-wrap gap-2">
              <Select value={draft.runtime} onValueChange={(runtime) => set({ runtime })}>
                <SelectTrigger aria-label="Runtime" className="h-8 w-32 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {RUNTIMES.map((r) => (
                    <SelectItem key={r.value} value={r.value} className="text-xs">
                      {r.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Input
                aria-label="Packages"
                value={draft.packages}
                onChange={(e) => set({ packages: e.target.value })}
                placeholder={draft.runtime === 'deno' ? 'Deno uses URL imports' : 'Packages (comma-separated)'}
                className="h-8 min-w-0 flex-[1_1_16rem] font-mono text-[13px]"
              />
            </div>
            <CodeInput
              label="Code"
              value={draft.code}
              onChange={(code) => set({ code })}
              language={runtime?.language}
              file={runtime?.file ?? 'Code'}
              example={runtime && CODE_STARTERS[runtime.value]}
              rows={7}
            />
            <div className="flex flex-wrap items-center gap-3">
              <span className="text-xs text-brand-main-400">Network</span>
              <Segmented label="Network" value={draft.network} options={NETWORK_MODES.map((n) => ({ value: n.value, label: n.label }))} onChange={(network) => set({ network })} />
            </div>
            {draft.network === 'whitelist' && (
              <Input
                aria-label="Allowed hosts"
                value={draft.hosts}
                onChange={(e) => set({ hosts: e.target.value })}
                placeholder="api.example.com, files.example.com"
                className="h-8 font-mono text-[13px]"
                {...replayMask}
              />
            )}
          </div>
        )}
      </BenchRow>

      {!proxy && (
        <BenchRow label="Inputs">
          {draft.schemaText === null ? (
            <InputRows rows={draft.inputs} onChange={(inputs) => set({ inputs })} />
          ) : (
            <CodeInput
              label="Inputs as JSON Schema"
              language="json"
              value={draft.schemaText}
              onChange={(schemaText) => set({ schemaText })}
              rows={6}
            />
          )}
          <div className="mt-2 flex items-center gap-2 text-xs text-brand-main-400">
            {draft.schemaText === null && (
              <>
                <button
                  type="button"
                  className={BENCH_LINK}
                  onClick={() => set({ inputs: [...draft.inputs, { name: '', type: 'string', required: false, description: '' }] })}
                >
                  Add an input
                </button>
                <span aria-hidden="true">·</span>
              </>
            )}
            <button type="button" className={BENCH_LINK} onClick={draft.schemaText === null ? toJson : toRows}>
              {draft.schemaText === null ? 'Edit as JSON Schema' : 'Edit as rows'}
            </button>
          </div>
          {schemaError && <p className="mt-1.5 text-xs text-[var(--es-bad)]">{schemaError}</p>}
        </BenchRow>
      )}

      {!proxy && (
        <BenchRow label="Limits">
          <div className="flex flex-wrap items-center gap-2 text-[13px] text-brand-main-200">
            Stops after
            <Input
              aria-label="Time limit in seconds"
              inputMode="numeric"
              value={draft.timeoutSec}
              onChange={(e) => set({ timeoutSec: e.target.value })}
              className={cn('h-8 w-16 font-mono text-[13px]')}
            />
            {draft.kind === 'code' ? (
              <>
                seconds, with
                <Input
                  aria-label="Memory in MB"
                  inputMode="numeric"
                  value={draft.memoryMb}
                  onChange={(e) => set({ memoryMb: e.target.value })}
                  className="h-8 w-20 font-mono text-[13px]"
                />
                MB of memory.
              </>
            ) : (
              'seconds.'
            )}
          </div>
        </BenchRow>
      )}
    </div>
  )
}
