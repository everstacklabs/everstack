import { useState, type FormEvent } from 'react'
import { ui } from '@everstack/ui'
import { Button, Input, toast } from '@everstack/ui/components'
import { ChevronDown, Plus, X } from 'lucide-react'
import {
  useCreatePrompt,
  useCreatePromptVersion,
  useUpdatePrompt,
} from '@/hooks/evaluations/use-prompts'
import {
  versionConfig,
  type Prompt,
  type PromptConfigInput,
  type PromptMessageInput,
  type PromptVersion,
} from '@/server/prompts'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { ModelPicker } from '@/components/providers/model-picker'
import { replayMask } from '@/lib/replay-privacy'
import { Check, Picker, fieldClass, fieldHint } from './definition-fields'
import {
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
} from './evaluation-form'
import { TemplateTextarea } from './template-textarea'

type Editor =
  | { kind: 'create' }
  | { kind: 'metadata'; prompt: Prompt }
  | { kind: 'version'; prompt: Prompt; base: PromptVersion | null }

const roles = [
  { id: 'system', label: 'System' },
  { id: 'user', label: 'User' },
  { id: 'assistant', label: 'Assistant' },
]
const labelClass =
  'grid min-w-0 gap-1.5 text-[13px] font-medium text-brand-main-100'

// Mount a fresh sheet for each editing session. The source version stays
// fixed during a refetch, even if another author publishes in the meantime.
export function PromptSheet({
  editor,
  onClose,
  onSaved,
}: {
  editor: Editor
  onClose: () => void
  onSaved: (id: string, version?: number) => void
}) {
  const prompt = editor.kind === 'create' ? undefined : editor.prompt
  const base = editor.kind === 'version' ? editor.base : null
  const [name, setName] = useState(prompt?.name ?? '')
  const [description, setDescription] = useState(prompt?.description ?? '')
  const [tags, setTags] = useState(prompt?.tags.join(', ') ?? '')
  const [withContent, setWithContent] = useState(editor.kind !== 'metadata')
  const [note, setNote] = useState('')
  const [messages, setMessages] = useState<PromptMessageInput[]>(
    () =>
      base?.messages.map((m) => ({
        role: m.role as PromptMessageInput['role'],
        content: m.content,
      })) ?? [
        { role: 'system', content: '' },
        { role: 'user', content: '{{input}}' },
      ],
  )
  const [config, setConfig] = useState(() => versionConfig(base))
  const [error, setError] = useState('')
  const create = useCreatePrompt()
  const revise = useCreatePromptVersion()
  const edit = useUpdatePrompt()
  const pending = create.isPending || revise.isPending || edit.isPending
  const title =
    editor.kind === 'metadata'
      ? 'Edit prompt details'
      : editor.kind === 'create'
        ? 'New prompt'
        : 'New version'
  const updateMessage = (index: number, patch: Partial<PromptMessageInput>) =>
    setMessages((prev) =>
      prev.map((m, i) => (i === index ? { ...m, ...patch } : m)),
    )
  const update = (patch: Partial<PromptConfigInput>) =>
    setConfig((c) => ({ ...c, ...patch }))
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (pending) return
    setError('')
    const nonEmpty = messages.filter((m) => m.content.trim())
    if (withContent && !nonEmpty.length) {
      setError('Enter at least one message.')
      return
    }
    if (editor.kind !== 'version' && !name.trim()) {
      setError('Enter a prompt name.')
      return
    }
    const details = {
      name: name.trim(),
      description: description.trim(),
      tags: [
        ...new Set(
          tags
            .split(',')
            .map((t) => t.trim())
            .filter(Boolean),
        ),
      ],
    }
    const content = {
      messages: nonEmpty,
      config: { ...base?.config, ...config },
      commitMessage: note.trim(),
    }
    try {
      if (editor.kind === 'version') {
        const { version } = await revise.mutateAsync({
          promptId: editor.prompt.id,
          ...content,
        })
        if (!version) throw new Error('No version was returned.')
        toast.success(`Saved version ${version.version}`)
        onSaved(editor.prompt.id, version.version)
      } else if (editor.kind === 'metadata') {
        await edit.mutateAsync({ id: editor.prompt.id, ...details })
        toast.success('Prompt details saved')
        onSaved(editor.prompt.id)
      } else {
        const { prompt } = await create.mutateAsync({
          ...details,
          ...(withContent ? content : {}),
        })
        if (!prompt) throw new Error('No prompt was returned.')
        toast.success('Prompt created')
        onSaved(prompt.id, prompt.latestVersion || undefined)
      }
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : 'Could not save the prompt.',
      )
    }
  }

  return (
    <ui.Sheet
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <ui.SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-[520px]`}
        {...replayMask}
      >
        <ui.SheetHeader>
          <ui.SheetTitle>{title}</ui.SheetTitle>
        </ui.SheetHeader>
        <form className="flex min-h-0 flex-1 flex-col" onSubmit={submit}>
          <ui.SheetBody className={evaluationSheetBodyClass}>
            <ui.SheetDescription className={fieldHint}>
              {editor.kind === 'create'
                ? 'Use a saved prompt in Playground and evaluations.'
                : editor.kind === 'metadata'
                  ? 'Changes apply to the library entry. Saved versions keep their messages and settings.'
                  : base
                    ? `Starting from v${base.version}. Existing versions and labels stay in place.`
                    : 'Set up the first version for this prompt.'}
            </ui.SheetDescription>
            <div className="space-y-4">
              {editor.kind !== 'version' && (
                <div className="space-y-3">
                  <label className={labelClass}>
                    Prompt name
                    <Input
                      className={fieldClass}
                      autoFocus
                      required
                      maxLength={255}
                      placeholder="Support answers"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                    />
                  </label>
                  <label className={labelClass}>
                    Description
                    <Input
                      className={fieldClass}
                      value={description}
                      placeholder="What is this prompt for?"
                      onChange={(e) => setDescription(e.target.value)}
                    />
                  </label>
                  <label className={labelClass}>
                    Tags
                    <Input
                      className={fieldClass}
                      value={tags}
                      placeholder="Separate tags with commas"
                      onChange={(e) => setTags(e.target.value)}
                    />
                  </label>
                </div>
              )}
              {editor.kind === 'create' && (
                <Check checked={withContent} onChange={setWithContent}>
                  Create version 1 now
                </Check>
              )}
              {withContent && (
                <>
                  <div className="space-y-3 border-y border-[var(--es-edge)] py-3">
                    {messages.map((m, i) => (
                      <div key={i} className="space-y-1.5">
                        <div className="flex items-center justify-between">
                          <Picker
                            value={m.role}
                            onChange={(role) =>
                              updateMessage(i, {
                                role: role as PromptMessageInput['role'],
                              })
                            }
                            options={roles}
                            placeholder="Message role"
                            className="h-7 min-w-28"
                          />
                          {messages.length > 1 && (
                            <QuietIconButton
                              label="Remove message"
                              icon={<X className="size-3.5" />}
                              onClick={() =>
                                setMessages((prev) =>
                                  prev.filter((_, idx) => idx !== i),
                                )
                              }
                            />
                          )}
                        </div>
                        <label>
                          <span className="sr-only">
                            {roles.find((r) => r.id === m.role)?.label} message{' '}
                            {i + 1}
                          </span>
                          <TemplateTextarea
                            value={m.content}
                            onChange={(e) =>
                              updateMessage(i, { content: e.target.value })
                            }
                            frameClassName="rounded-md border border-[var(--es-edge-strong)] focus-within:border-brand-main-300"
                            highlight={config.templating !== 'none'}
                            textClassName="px-3 py-2 font-mono text-xs leading-relaxed"
                            rows={m.role === 'system' ? 4 : 2}
                            placeholder={
                              m.role === 'user'
                                ? '{{input}}'
                                : m.role === 'system'
                                  ? 'Instructions for the model'
                                  : 'Example answer'
                            }
                            className="min-h-14 resize-y placeholder:text-brand-main-400"
                          />
                        </label>
                      </div>
                    ))}
                    <div className="flex items-center justify-between gap-3">
                      <p className={fieldHint}>
                        {config.templating === 'none'
                          ? 'Messages are sent as written.'
                          : 'Use {{input}} for the row or {{input.field}} for a value.'}
                      </p>
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        onClick={() =>
                          setMessages([
                            ...messages,
                            { role: 'user', content: '' },
                          ])
                        }
                      >
                        <Plus className="size-3" />
                        Message
                      </Button>
                    </div>
                  </div>
                  <details className="group space-y-3">
                    <summary className="flex cursor-pointer list-none items-center justify-between gap-2 text-[13px] text-brand-main-100">
                      <span className="shrink-0 font-medium">
                        Model settings
                      </span>
                      <span className="ml-auto truncate text-xs text-brand-main-300">
                        {config.model || 'Choose when running'}
                      </span>
                      <ChevronDown className="size-3.5 shrink-0 group-open:rotate-180" />
                    </summary>
                    <div className="flex items-center gap-2">
                      <ModelPicker
                        value={config.model ?? ''}
                        onChange={(model) => update({ model })}
                        placeholder="Choose a default model"
                        variant="compact"
                      />
                      {config.model && (
                        <Button
                          size="xs"
                          type="button"
                          variant="ghost"
                          onClick={() => update({ model: undefined })}
                        >
                          Clear
                        </Button>
                      )}
                    </div>
                    <div className="grid grid-cols-3 gap-2">
                      {(
                        [
                          ['temperature', 'Temperature', 0, 2],
                          ['topP', 'Top P', 0, 1],
                          ['maxTokens', 'Max tokens', 1, undefined],
                        ] as const
                      ).map(([key, label, min, max]) => (
                        <label key={key} className={labelClass}>
                          {label}
                          <Input
                            type="number"
                            className={fieldClass}
                            min={min}
                            max={max}
                            step={key === 'maxTokens' ? 1 : 'any'}
                            placeholder="Default"
                            value={config[key] ?? ''}
                            onChange={(e) =>
                              update({
                                [key]:
                                  e.target.value === ''
                                    ? undefined
                                    : Number(e.target.value),
                              })
                            }
                          />
                        </label>
                      ))}
                    </div>
                    <div className="flex flex-wrap items-center gap-3">
                      <Picker
                        placeholder="Variables"
                        value={config.templating ?? 'mustache'}
                        options={[
                          { id: 'mustache', label: 'Mustache' },
                          { id: 'jinja', label: 'Jinja' },
                          { id: 'none', label: 'No variables' },
                        ]}
                        onChange={(v) =>
                          update({
                            templating: v as PromptConfigInput['templating'],
                          })
                        }
                      />
                      <Check
                        checked={config.outputFormat === 'json_object'}
                        onChange={(json) =>
                          update({
                            outputFormat: json ? 'json_object' : 'text',
                          })
                        }
                      >
                        JSON output
                      </Check>
                    </div>
                  </details>
                  <label className={labelClass}>
                    Version note
                    <Input
                      className={fieldClass}
                      placeholder={base ? 'What changed?' : 'Optional'}
                      value={note}
                      onChange={(e) => setNote(e.target.value)}
                    />
                  </label>
                </>
              )}
              {error && (
                <p role="alert" className="text-[13px] text-danger">
                  {error}
                </p>
              )}
            </div>
          </ui.SheetBody>
          <ui.SheetFooter className={evaluationSheetFooterClass}>
            <Button
              type="button"
              variant="outline"
              disabled={pending}
              onClick={onClose}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={pending}>
              {pending
                ? 'Saving…'
                : editor.kind === 'create'
                  ? 'Create prompt'
                  : editor.kind === 'version'
                    ? 'Save version'
                    : 'Save details'}
            </Button>
          </ui.SheetFooter>
        </form>
      </ui.SheetContent>
    </ui.Sheet>
  )
}
