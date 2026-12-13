import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import {
  BookOpen,
  Check,
  ChevronsUpDown,
  Blocks,
  X,
  GitCompare,
  Plus,
  Save,
  Search,
  Settings2,
  SlidersHorizontal,
  Workflow,
  Columns2,
} from 'lucide-react'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import {
  MAX_VARIANTS,
  usePlaygroundStore,
  type PlaygroundVariant,
  type TemplatingEngine,
} from '@/stores/playground-store'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { commonDraft, withDraft } from './conversation'
import { MessageComposer } from './message-composer'
import { PromptDiff } from './prompt-diff'
import { TaskTypeEditor } from './task-type-editor'
import { LoadPromptDialog, SavePromptDialog } from './prompt-dialogs'

const {
  Popover,
  PopoverTrigger,
  PopoverContent,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
  SheetBody,
} = ui
export const letter = (index: number) => String.fromCharCode(65 + index)
export const taskName = (task: PlaygroundVariant) =>
  task.workflow?.name ||
  task.model ||
  (task.type === 'prompt' ? 'Prompt' : task.type)
const field =
  'w-full rounded-md border border-brand-main-600 bg-brand-main-950 px-2.5 py-2 text-sm text-brand-main-50 outline-none focus:border-brand-secondary-500 placeholder:text-brand-main-200'

export function ModelMark({ model }: { model: string }) {
  const provider = model.startsWith('@') ? model.slice(1).split('/')[0] : ''
  const asset = getProviderAsset(provider)
  return asset.type === 'image' ? (
    <img
      src={asset.value}
      alt=""
      className={
        'size-4 shrink-0 object-contain ' + (asset.light ? 'dark:invert' : '')
      }
    />
  ) : (
    <Blocks className="size-4 shrink-0 text-brand-secondary-300" />
  )
}

export const shortName = (model: string) => model.replace(/^@[^/]+\//, '')

function ModelControl({
  task,
  compare,
  onWorkflow,
}: {
  task: PlaygroundVariant
  compare?: boolean
  onWorkflow?: () => void
}) {
  const { data, isLoading, isError, refetch } = useGatewayModels()
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState('')
  const update = usePlaygroundStore((s) => s.updateVariant)
  const models = (data ?? []).flatMap((group) =>
    group.models.map((model) => '@' + group.provider + '/' + model),
  )
  const matches = models.filter((model) =>
    model.toLowerCase().includes(filter.trim().toLowerCase()),
  )
  const choose = (model: string) => {
    const store = usePlaygroundStore.getState()
    if (compare) {
      if (store.variants.length >= MAX_VARIANTS) return
      if (task.type === 'prompt') store.addVariant(task.id)
      else store.addTask('prompt')
      const created = usePlaygroundStore.getState().variants.at(-1)!
      if (task.type !== 'prompt') {
        const shared = commonDraft(store.variants)
        if (shared)
          usePlaygroundStore.setState((s) => ({
            variants: s.variants.map((v) =>
              v === created ? withDraft(v, shared) : v,
            ),
          }))
      }
      update(created.id, { model })
    } else update(task.id, { model })
    setOpen(false)
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        setFilter('')
      }}
    >
      <PopoverTrigger asChild>
        <button
          className="inline-flex min-w-0 items-center gap-2 rounded-md px-2.5 py-2 text-[13px] font-medium hover:bg-brand-main-700"
          aria-label={compare ? 'Compare' : 'Select model'}
          title={compare ? 'Add another model' : 'Change model'}
        >
          {compare ? (
            <>
              <Plus className="size-3.5" />
              Compare
            </>
          ) : (
            <>
              <ModelMark model={task.model} />
              <span className="max-w-48 truncate">
                {shortName(task.model) || 'Select model'}
              </span>
              <ChevronsUpDown className="size-3.5 text-brand-main-200" />
            </>
          )}
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        className="w-[min(360px,90vw)] p-1.5 text-xs"
      >
        <label className="flex items-center gap-2 border-b border-brand-main-600 px-2 py-2">
          <Search className="size-4 text-brand-main-200" />
          <input
            className="w-full bg-transparent outline-none"
            placeholder="Search or enter a model ID"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            onKeyDown={(e) => {
              if (
                e.key === 'Enter' &&
                !e.nativeEvent.isComposing &&
                filter.trim()
              ) {
                e.preventDefault()
                choose(matches[0] ?? filter.trim())
              }
            }}
          />
        </label>
        <div className="max-h-64 overflow-auto pt-1">
          {isLoading && <p className="p-2">Loading models…</p>}
          {isError && (
            <button
              className="p-2 text-brand-secondary-300"
              onClick={() => void refetch()}
            >
              Couldn’t load models. Retry
            </button>
          )}
          {!isLoading && !isError && !models.length && (
            <p className="p-2">
              No models configured. Enter a gateway model ID.
            </p>
          )}
          {matches.map((model) => (
            <button
              key={model}
              onClick={() => choose(model)}
              className="flex w-full items-center gap-2 rounded p-2 text-left hover:bg-brand-main-700"
            >
              <ModelMark model={model} />
              <span className="min-w-0 flex-1 break-all">{model}</span>
              {!compare && task.model === model && <Check className="size-4" />}
            </button>
          ))}
          {filter.trim() && !matches.includes(filter.trim()) && (
            <button
              className="w-full break-all p-2 text-left text-brand-secondary-300 hover:bg-brand-main-700"
              onClick={() => choose(filter.trim())}
            >
              Use “{filter.trim()}”
            </button>
          )}
        </div>
        {onWorkflow && (
          <button
            type="button"
            className="flex w-full items-center gap-2 border-t border-brand-main-600 px-2 py-2.5 hover:bg-brand-main-700"
            onClick={() => {
              setOpen(false)
              onWorkflow()
            }}
          >
            <Workflow className="size-4" /> Select workflow
          </button>
        )}
      </PopoverContent>
    </Popover>
  )
}

function Parameters({ task }: { task: PlaygroundVariant }) {
  const update = usePlaygroundStore((s) => s.updateVariant)
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          variant="transparent"
          size="icon"
          aria-label="Model settings"
          title="Model settings"
        >
          <Settings2 className="size-3.5" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="grid max-h-[75dvh] overflow-auto w-[min(310px,92vw)] gap-4 text-xs text-brand-main-100"
      >
        <div className="flex items-center justify-between">
          <strong className="text-sm text-brand-main-50">Model settings</strong>
          <button
            className="text-brand-secondary-300"
            onClick={() =>
              update(task.id, {
                temperature: 0.7,
                topP: undefined,
                maxTokens: undefined,
                outputFormat: 'text',
                templating: 'mustache',
              })
            }
          >
            Reset
          </button>
        </div>
        {(['temperature', 'topP'] as const).map((key) => (
          <label key={key} className="grid gap-1.5">
            <span className="flex justify-between">
              {key === 'temperature' ? 'Temperature' : 'Top P'}
              <span className="font-mono">{task[key] ?? 'Default'}</span>
            </span>
            <input
              className="w-full accent-brand-secondary-500"
              type="range"
              min={0}
              max={key === 'temperature' ? 2 : 1}
              step={0.01}
              value={task[key] ?? 1}
              onChange={(e) =>
                update(task.id, { [key]: Number(e.target.value) })
              }
            />
          </label>
        ))}
        <label className="grid gap-1.5">
          Max tokens
          <input
            className={field}
            type="number"
            min={1}
            max={2147483647}
            placeholder="Model default"
            value={task.maxTokens ?? ''}
            onChange={(e) =>
              update(task.id, {
                maxTokens: e.target.value
                  ? Math.max(
                      1,
                      Math.min(2147483647, Math.floor(Number(e.target.value))),
                    )
                  : undefined,
              })
            }
          />
        </label>
        <label className="grid gap-1.5">
          Output format
          <select
            className={field}
            value={task.outputFormat ?? 'text'}
            onChange={(e) =>
              update(task.id, {
                outputFormat:
                  e.target.value === 'text' ? 'text' : 'json_object',
              })
            }
          >
            <option value="text">Text</option>
            <option value="json_object">JSON object</option>
          </select>
        </label>
        <label className="grid gap-1.5">
          Template
          <select
            className={field}
            value={task.templating}
            onChange={(e) =>
              update(task.id, {
                templating: e.target.value as TemplatingEngine,
              })
            }
          >
            <option value="mustache">Mustache variables</option>
            <option value="jinja">Jinja variables</option>
            <option value="none">Plain text</option>
          </select>
        </label>
      </PopoverContent>
    </Popover>
  )
}

export function ModelBar({ disabled = false }: { disabled?: boolean }) {
  const { variants, removeVariant, updateVariant, addTask } =
    usePlaygroundStore()
  const [configure, setConfigure] = useState<string>()
  const target = variants.find((v) => v.id === configure)
  const workflow = () => {
    const shared = commonDraft(variants)
    addTask('workflow')
    const added = usePlaygroundStore.getState().variants.at(-1)!
    if (shared)
      usePlaygroundStore.setState((s) => ({
        variants: s.variants.map((v) =>
          v === added ? withDraft(v, shared) : v,
        ),
      }))
    setConfigure(added.id)
  }
  return (
    <fieldset
      disabled={disabled}
      className="flex min-w-0 flex-wrap items-center gap-2"
    >
      {variants.map((task, index) => (
        <div
          key={task.id}
          className="flex min-w-0 items-center rounded-lg border border-brand-main-600 bg-brand-main-950 text-brand-main-50"
        >
          {variants.length > 1 && (
            <span className="pl-2.5 font-mono text-[11px] text-brand-secondary-300">
              {letter(index)}
            </span>
          )}
          {task.type === 'prompt' ? (
            <>
              <ModelControl
                task={task}
                onWorkflow={
                  variants.length === 1 && !task.model
                    ? () => {
                        updateVariant(task.id, {
                          type: 'workflow',
                          workflow: {},
                        })
                        setConfigure(task.id)
                      }
                    : undefined
                }
              />
              <Parameters task={task} />
            </>
          ) : (
            <button
              onClick={() => setConfigure(task.id)}
              className="inline-flex min-w-0 items-center gap-2 px-2.5 py-2 text-xs"
            >
              <Workflow className="size-4" />
              <span className="truncate">
                {task.workflow?.name || 'Select workflow'}
              </span>
            </button>
          )}
          {variants.length > 1 && (
            <button
              className="p-2 text-brand-main-200 hover:text-brand-main-50"
              aria-label="Remove model"
              onClick={() => removeVariant(task.id)}
            >
              <X className="size-3.5" />
            </button>
          )}
        </div>
      ))}
      {variants.length < MAX_VARIANTS && (
        <ModelControl task={variants[0]} compare onWorkflow={workflow} />
      )}
      {target && (
        <Sheet open onOpenChange={() => setConfigure(undefined)}>
          <SheetContent className="w-full sm:max-w-md">
            <SheetHeader className="flex-col gap-1 py-4 pr-2">
              <SheetTitle>Workflow</SheetTitle>
              <SheetDescription>
                Run a saved workflow with this input.
              </SheetDescription>
            </SheetHeader>
            <SheetBody className="p-4">
              <TaskTypeEditor variant={target} />
              <Button
                className="mt-4"
                variant="outline"
                onClick={() => {
                  updateVariant(target.id, {
                    type: 'prompt',
                    workflow: undefined,
                  })
                  setConfigure(undefined)
                }}
              >
                Use a model instead
              </Button>
            </SheetBody>
          </SheetContent>
        </Sheet>
      )}
    </fieldset>
  )
}

export function PromptSettings({ onEdit }: { onEdit: () => void }) {
  const { variants } = usePlaygroundStore()
  const [active, setActive] = useState<string>()
  const [open, setOpen] = useState(false)
  const [dialog, setDialog] = useState<'load' | 'save'>()
  const [diff, setDiff] = useState(false)
  const task = variants.find((v) => v.id === active) ?? variants[0]
  return (
    <>
      <button
        className="inline-flex items-center gap-1.5 rounded-md px-2 py-1.5 text-xs text-brand-main-100 hover:bg-brand-main-700"
        onClick={() => {
          setOpen(true)
          setDiff(false)
        }}
      >
        <SlidersHorizontal className="size-3.5" />
        Edit prompt
      </button>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent className="w-full sm:max-w-lg">
          <SheetHeader className="flex-col gap-1 py-4 pr-2">
            <SheetTitle>Edit prompt</SheetTitle>
            <SheetDescription>
              Change instructions and conversation history for each model. The
              last user message is the prompt.
            </SheetDescription>
          </SheetHeader>
          <SheetBody className="space-y-4 p-4">
            {variants.length > 1 && (
              <div className="flex flex-wrap gap-2">
                {variants.map((v, i) => (
                  <Button
                    key={v.id}
                    size="xs"
                    variant={v === task ? 'default' : 'outline'}
                    className="max-w-full px-3"
                    onClick={() => {
                      setActive(v.id)
                      setDiff(false)
                    }}
                  >
                    <span className="truncate">
                      {letter(i)} · {shortName(taskName(v))}
                    </span>
                  </Button>
                ))}
              </div>
            )}
            <div className="flex flex-wrap gap-2">
              {task.type === 'prompt' && (
                <>
                  <Button
                    variant="outline"
                    size="xs"
                    onClick={() => setDialog('load')}
                  >
                    <BookOpen className="size-3.5" />
                    Load prompt
                  </Button>
                  <Button
                    variant="outline"
                    size="xs"
                    onClick={() => setDialog('save')}
                  >
                    <Save className="size-3.5" />
                    Save prompt
                  </Button>
                </>
              )}
              {task !== variants[0] && (
                <Button
                  variant="transparent"
                  size="xs"
                  onClick={() => setDiff(!diff)}
                >
                  <GitCompare className="size-3.5" />
                  {diff ? 'Edit' : 'Diff vs A'}
                </Button>
              )}
            </div>
            {diff ? (
              <div className="h-96">
                <PromptDiff base={variants[0]} variant={task} />
              </div>
            ) : (
              <MessageComposer key={task.id} variantId={task.id} />
            )}
            {variants.length > 1 && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  if (
                    !window.confirm(
                      'Replace the messages for all other models with this prompt?',
                    )
                  )
                    return
                  usePlaygroundStore.setState({
                    variants: variants.map((v) =>
                      v === task
                        ? v
                        : {
                            ...v,
                            messages: task.messages.map((m) => ({ ...m })),
                            templating: task.templating,
                          },
                    ),
                  })
                }}
              >
                <Columns2 />
                Use this prompt for all
              </Button>
            )}
            <Button
              className="w-full"
              onClick={() => {
                setOpen(false)
                onEdit()
              }}
            >
              Use prompt
            </Button>
          </SheetBody>
        </SheetContent>
      </Sheet>
      {dialog === 'load' && (
        <LoadPromptDialog
          variantId={task.id}
          open
          onOpenChange={() => setDialog(undefined)}
        />
      )}
      {dialog === 'save' && (
        <SavePromptDialog
          configVariant={task}
          open
          onOpenChange={() => setDialog(undefined)}
        />
      )}
    </>
  )
}
