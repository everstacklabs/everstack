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

const EMPTY_SAVE_MESSAGES: ComposerMessage[] = []

const {
  Badge,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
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

}
