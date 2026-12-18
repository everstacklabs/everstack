import { ListEmpty } from '@/components/layout/shell/list-empty'
import { FileText } from 'lucide-react'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import {
  useCreatePrompt,
  useCreatePromptVersion,
  usePrompts,
} from '@/hooks/evaluations/use-prompts'
import {
  getPromptVersion,
  versionConfig,
  type PromptMessageInput,
} from '@/server/prompts'
import {
  usePlaygroundStore,
  type ComposerMessage,
  type PlaygroundRole,
  type PlaygroundVariant,
} from '@/stores/playground-store'

import {
  EvaluationField,
  evaluationInputClass,
  evaluationSelectContentClass,
  evaluationSelectTriggerClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
} from '@/components/evaluations/evaluation-form'
import { fieldHint } from '@/components/evaluations/definition-fields'

const EMPTY_SAVE_MESSAGES: ComposerMessage[] = []

const {
  Badge,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} = ui

const NEW_PROMPT = '__new__'

type DialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Pick a prompt from the library and load its latest version into the composer. */
export function LoadPromptDialog({
  open,
  onOpenChange,
  variantId,
}: DialogProps & { variantId: string }) {
  const { data: prompts, isLoading } = usePrompts()
  const loadConversation = usePlaygroundStore((s) => s.loadConversation)
  const [loadingId, setLoadingId] = useState<string | null>(null)

  const load = async (promptId: string, name: string) => {
    setLoadingId(promptId)
    try {
      const response = await getPromptVersion({ promptId })
      const version = response.version
      if (!version || version.messages.length === 0) {
        toast.error('This prompt has no versions yet')
        return
      }
      const { model, temperature, ...settings } = versionConfig(version)
      loadConversation({
        variantId,
        settings,
        messages: version.messages.map((m) => ({
          role: (m.role as PlaygroundRole) || 'user',
          text: m.content,
        })),
        model,
        temperature,
      })
      toast.success(`Loaded ${name} v${version.version}`)
      onOpenChange(false)
    } catch (err) {
      toast.error((err as Error)?.message ?? 'Failed to load prompt')
    } finally {
      setLoadingId(null)
    }
  }

  const list = prompts?.filter((p) => p.versionCount > 0) ?? []

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-md`}
      >
        <SheetHeader>
          <SheetTitle>Load prompt</SheetTitle>
          <SheetDescription className="sr-only">
            Replace the messages with the latest version of a saved prompt.
          </SheetDescription>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass}>
          <p className={fieldHint}>
            Replaces the messages with the latest version of a saved prompt.
          </p>
          {isLoading ? (
            <p role="status" className={fieldHint}>
              Loading prompts…
            </p>
          ) : list.length === 0 ? (
            <ListEmpty compact icon={FileText} title="No saved prompts">
              Save the current conversation to reuse it as a prompt.
            </ListEmpty>
          ) : (
            <div className="divide-y divide-[var(--es-edge)] border-y border-[var(--es-edge)]">
              {list.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  disabled={loadingId !== null}
                  onClick={() => void load(p.id, p.name)}
                  className="block w-full px-2 py-2.5 text-left transition-colors hover:bg-[var(--es-hover)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:opacity-50"
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-sm font-medium text-brand-main-50">
                      {p.name}
                    </span>
                    <span className="font-mono text-xs text-brand-main-300">
                      v{p.latestVersion}
                    </span>
                    {Object.keys(p.labels ?? {}).map((label) => (
                      <Badge
                        key={label}
                        variant="outline"
                        className="text-[11px]"
                      >
                        {label}
                      </Badge>
                    ))}
                    {loadingId === p.id && (
                      <span className="ml-auto text-xs text-brand-main-300">
                        Loading…
                      </span>
                    )}
                  </span>
                  {p.description && (
                    <span className="mt-0.5 block truncate text-xs text-brand-main-300">
                      {p.description}
                    </span>
                  )}
                </button>
              ))}
            </div>
          )}
        </SheetBody>
      </SheetContent>
    </Sheet>
  )
}

type SavePromptDialogProps = DialogProps & {
  /** Variant whose model/params are captured as the version's config. */
  configVariant?: PlaygroundVariant
}

/** Save the composer as a new prompt, or as a new version of an existing one. */
export function SavePromptDialog({
  open,
  onOpenChange,
  configVariant,
}: SavePromptDialogProps) {
  const { data: prompts } = usePrompts()
  // Save the target task's prompt (its own messages); fall back to the base task.
  const messages = usePlaygroundStore(
    (s) =>
      (configVariant
        ? s.variants.find((v) => v.id === configVariant.id)?.messages
        : s.variants[0]?.messages) ?? EMPTY_SAVE_MESSAGES,
  )
  const createPromptMutation = useCreatePrompt()
  const createVersionMutation = useCreatePromptVersion()

  const [target, setTarget] = useState(NEW_PROMPT)
  const [name, setName] = useState('')
  const [commitMessage, setCommitMessage] = useState('')
  const pending =
    createPromptMutation.isPending || createVersionMutation.isPending

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const content: PromptMessageInput[] = messages
      .filter((m) => m.text.trim())
      .map((m) => ({ role: m.role, content: m.text }))
    if (content.length === 0) {
      toast.error('The conversation is empty')
      return
    }
    const config = configVariant
      ? {
          model: configVariant.model || undefined,
          temperature: configVariant.temperature,
          topP: configVariant.topP,
          maxTokens: configVariant.maxTokens,
          outputFormat: configVariant.outputFormat,
          templating: configVariant.templating,
        }
      : undefined
    try {
      if (target === NEW_PROMPT) {
        if (!name.trim()) {
          toast.error('Give the prompt a name')
          return
        }
        await createPromptMutation.mutateAsync({
          name: name.trim(),
          messages: content,
          config,
          commitMessage: commitMessage || undefined,
        })
        toast.success(`Prompt "${name.trim()}" created`)
      } else {
        const prompt = prompts?.find((p) => p.id === target)
        await createVersionMutation.mutateAsync({
          promptId: target,
          messages: content,
          config,
          commitMessage: commitMessage || undefined,
        })
        toast.success(
          `Saved as ${prompt?.name ?? 'prompt'} v${(prompt?.latestVersion ?? 0) + 1}`,
        )
      }
      setName('')
      setCommitMessage('')
      onOpenChange(false)
    } catch (err) {
      toast.error((err as Error)?.message ?? 'Failed to save prompt')
    }
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-md`}
      >
        <SheetHeader>
          <SheetTitle>Save prompt</SheetTitle>
          <SheetDescription className="sr-only">
            Save the conversation as a versioned prompt.
          </SheetDescription>
        </SheetHeader>
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col">
          <SheetBody className={evaluationSheetBodyClass}>
            <p className={fieldHint}>
              Saves the conversation
              {configVariant?.model ? ` and ${configVariant.model}` : ''} as a
              new prompt version in Prompts.
            </p>
            <EvaluationField label="Save as">
              <Select value={target} onValueChange={setTarget}>
                <SelectTrigger
                  aria-label="Save as"
                  className={evaluationSelectTriggerClass}
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className={evaluationSelectContentClass}>
                  <SelectItem value={NEW_PROMPT}>New prompt</SelectItem>
                  {(prompts ?? []).map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name} (new version v{p.latestVersion + 1})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </EvaluationField>
            {target === NEW_PROMPT && (
              <EvaluationField label="Name" htmlFor="save-prompt-name">
                <Input
                  id="save-prompt-name"
                  placeholder="support-triage"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  className={evaluationInputClass}
                />
              </EvaluationField>
            )}
            <EvaluationField
              label="Commit message"
              htmlFor="save-commit-message"
            >
              <Input
                id="save-commit-message"
                placeholder="What changed?"
                value={commitMessage}
                onChange={(e) => setCommitMessage(e.target.value)}
                className={evaluationInputClass}
              />
            </EvaluationField>
          </SheetBody>
          <SheetFooter className={evaluationSheetFooterClass}>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? 'Saving…' : 'Save prompt'}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
