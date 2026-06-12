import { useMemo, useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
    useCreatePromptVersion,
    usePrompt,
    usePromptVersions,
    useSetPromptLabels,
} from '@/hooks/evaluations/use-prompts'
import { versionConfig, type PromptMessageInput, type PromptVersion } from '@/server/prompts'
import { usePlaygroundStore, type PlaygroundRole } from '@/stores/playground-store'
import { diffWords, type DiffOp } from '@/lib/diff'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
    ArrowLeft,
    GitCompare,
    Play,
    Plus,
    Tag,
    X,
} from 'lucide-react'

const {
    Badge,
    Card,
    Input,
    Label,
    Sheet,
    SheetBody,
    SheetContent,
    SheetDescription,
    SheetHeader,
    SheetTitle,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Textarea,
} = ui

export const Route = createFileRoute('/evaluations/prompts-library_/$promptId')({
    component: PromptDetailPage,
})

const roleStyles: Record<string, string> = {
    system: 'text-amber-300/90 border-amber-400/30 bg-amber-400/5',
    user: 'text-brand-secondary-300 border-brand-secondary-500/30 bg-brand-secondary-500/5',
    assistant: 'text-emerald-300/90 border-emerald-400/30 bg-emerald-400/5',
}

function PromptDetailPage() {
    const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Prompt Management"
                description="Version and manage prompt templates for consistent evaluation workflows."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <PromptDetailContent />
}

function PromptDetailContent() {
    const { promptId } = Route.useParams()
    const navigate = useNavigate()
    const { data: prompt, isLoading: promptLoading } = usePrompt(promptId)
    const { data: versions, isLoading: versionsLoading } = usePromptVersions(promptId)

    const [selectedVersion, setSelectedVersion] = useState<number | null>(null)
    const [showDiff, setShowDiff] = useState(false)
    const [newVersionOpen, setNewVersionOpen] = useState(false)

    const loadConversation = usePlaygroundStore((s) => s.loadConversation)

    const sorted = versions ?? []
    const current =
        sorted.find((v) => v.version === selectedVersion) ?? sorted[0] ?? null
    const previous = current
        ? sorted.find((v) => v.version < current.version) ?? null
        : null

    const openInPlayground = (version: PromptVersion) => {
        const config = versionConfig(version)
        loadConversation({
            messages: version.messages.map((m) => ({
                role: (m.role as PlaygroundRole) || 'user',
                text: m.content,
            })),
            model: config.model,
            temperature: config.temperature,
        })
        void navigate({ to: '/evaluations/playground' })
        toast.success(`Loaded ${prompt?.name ?? 'prompt'} v${version.version} into the playground`)
    }

    if (promptLoading || versionsLoading) {
        return (
            <div className="flex-1 h-full flex items-center justify-center text-white/70">
                <Loader loaderText="Loading prompt..." />
            </div>
        )
    }

    if (!prompt) {
        return (
            <div className="flex-1 h-full flex flex-col items-center justify-center gap-3 text-white/50 text-sm">
                Prompt not found.
                <Link
                    to="/evaluations/prompts-library"
                    className="text-brand-secondary-300 hover:text-brand-secondary-200 inline-flex items-center gap-1 text-xs"
                >
                    <ArrowLeft className="h-3 w-3" /> Back to library
                </Link>
            </div>
        )
    }

    return (
        <div className="flex flex-col h-full w-full overflow-hidden p-4 gap-3">
            {/* Header */}
            <div className="shrink-0 flex items-start justify-between gap-3">
                <div className="min-w-0">
                    <div className="flex items-center gap-2">
                        <Link
                            to="/evaluations/prompts-library"
                            className="text-white/40 hover:text-white transition-colors"
                            title="Back to library"
                        >
                            <ArrowLeft className="h-4 w-4" />
                        </Link>
                        <h2 className="text-base font-medium text-white truncate">{prompt.name}</h2>
                        {prompt.tags?.map((tag) => (
                            <Badge
                                key={tag}
                                variant="outline"
                                className="text-[10px] border-brand-main-500 text-white/60"
                            >
                                {tag}
                            </Badge>
                        ))}
                    </div>
                    {prompt.description && (
                        <p className="text-xs text-white/50 mt-1 ml-6">{prompt.description}</p>
                    )}
                </div>
                <div className="flex items-center gap-2 shrink-0">
                    {current && (
                        <Button size="sm" variant="outline" onClick={() => openInPlayground(current)}>
                            <Play className="h-3 w-3 mr-1" /> Open in playground
                        </Button>
                    )}
                    <Button size="sm" onClick={() => setNewVersionOpen(true)}>
                        <Plus className="h-3 w-3 mr-1" /> New version
                    </Button>
                </div>
            </div>

            {sorted.length === 0 ? (
                <Card className="border-brand-main-500 bg-brand-main-900/40 flex-1 flex flex-col items-center justify-center gap-2">
                    <p className="text-sm text-white/50">No versions yet.</p>
                    <p className="text-xs text-white/30 max-w-sm text-center">
                        Create version 1 here, or build the conversation in the playground
                        and save it to this prompt.
                    </p>
                    <Button size="sm" className="mt-2" onClick={() => setNewVersionOpen(true)}>
                        <Plus className="h-3 w-3 mr-1" /> Create version 1
                    </Button>
                </Card>
            ) : (
                <div className="flex gap-3 flex-1 min-h-0">
                    {/* Version history */}
                    <Card className="border-brand-main-500 bg-brand-main-900/40 w-[260px] shrink-0 overflow-hidden flex flex-col">
                        <div className="px-3 py-2 border-b border-brand-main-700 text-sm font-medium text-white">
                            Versions
                        </div>
                        <div className="flex-1 overflow-auto">
                            {sorted.map((v) => (
                                <button
                                    key={v.id}
                                    type="button"
                                    onClick={() => setSelectedVersion(v.version)}
                                    className={cn(
                                        'w-full text-left px-3 py-2 border-b border-brand-main-700/50 hover:bg-brand-main-800/60 transition-colors',
                                        current?.version === v.version && 'bg-brand-main-800/80',
                                    )}
                                >
                                    <div className="flex items-center gap-2">
                                        <span className="text-xs font-mono text-brand-secondary-200">
                                            v{v.version}
                                        </span>
                                        {v.labels?.map((label) => (
                                            <Badge
                                                key={label}
                                                variant="outline"
                                                className="text-[10px] border-emerald-400/30 text-emerald-300"
                                            >
                                                {label}
                                            </Badge>
                                        ))}
                                    </div>
                                    <div className="text-[11px] text-white/50 truncate mt-0.5">
                                        {v.commitMessage || 'No commit message'}
                                    </div>
                                    <div className="text-[10px] text-white/30 mt-0.5">
                                        {v.createdAt ? formatTimestamp(v.createdAt) : ''}
                                    </div>
                                </button>
                            ))}
                        </div>
                    </Card>

                    {/* Version content */}
                    {current && (
                        <Card className="border-brand-main-500 bg-brand-main-900/40 flex-1 min-w-0 overflow-hidden flex flex-col">
                            <div className="px-3 py-2 border-b border-brand-main-700 flex items-center gap-3">
                                <span className="text-sm font-medium text-white">
                                    Version {current.version}
                                </span>
                                <ConfigSummary version={current} />
                                <div className="ml-auto flex items-center gap-2">
                                    {previous && (
                                        <button
                                            type="button"
                                            onClick={() => setShowDiff((d) => !d)}
                                            className={cn(
                                                'inline-flex items-center gap-1 text-[11px] rounded border px-2 py-0.5 transition-colors',
                                                showDiff
                                                    ? 'border-brand-secondary-500/50 text-brand-secondary-300'
                                                    : 'border-brand-main-500 text-white/50 hover:text-white',
                                            )}
                                        >
                                            <GitCompare className="h-3 w-3" />
                                            Diff vs v{previous.version}
                                        </button>
                                    )}
                                    <LabelsEditor promptId={promptId} version={current} />
                                </div>
                            </div>
                            <div className="flex-1 overflow-auto p-3 space-y-2">
                                {current.messages.map((m, i) => (
                                    <div
                                        key={`${current.id}-${i}`}
                                        className="rounded border border-brand-main-600 bg-brand-main-800/40"
                                    >
                                        <div className="px-2 pt-1.5">
                                            <span
                                                className={cn(
                                                    'rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide',
                                                    roleStyles[m.role] ?? roleStyles.user,
                                                )}
                                            >
                                                {m.role}
                                            </span>
                                        </div>
                                        <div className="px-2 py-1.5 text-xs font-mono text-zinc-200 whitespace-pre-wrap leading-relaxed">
                                            {showDiff && previous ? (
                                                <MessageDiff
                                                    previous={previous.messages[i]?.content ?? ''}
                                                    current={m.content}
                                                />
                                            ) : (
                                                m.content
                                            )}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        </Card>
                    )}
                </div>
            )}

            <NewVersionSheet
                open={newVersionOpen}
                onOpenChange={setNewVersionOpen}
                promptId={promptId}
                baseVersion={current}
                nextVersion={(prompt.latestVersion ?? 0) + 1}
            />
        </div>
    )
}

function ConfigSummary({ version }: { version: PromptVersion }) {
    const config = versionConfig(version)
    const parts: string[] = []
    if (config.model) parts.push(config.model)
    if (config.temperature !== undefined) parts.push(`temp ${config.temperature}`)
    if (config.maxTokens !== undefined) parts.push(`max ${config.maxTokens}`)
    if (parts.length === 0) return null
    return <span className="text-[10px] font-mono text-white/40">{parts.join(' · ')}</span>
}

function MessageDiff({ previous, current }: { previous: string; current: string }) {
    const ops = useMemo(() => diffWords(previous, current), [previous, current])
    return (
        <>
            {ops.map((op: DiffOp, i: number) => (
                <span
                    key={i}
                    className={cn(
                        op.type === 'insert' && 'bg-emerald-500/20 text-emerald-200',
                        op.type === 'delete' && 'bg-rose-500/20 text-rose-300 line-through',
                    )}
                >
                    {op.value}
                </span>
            ))}
        </>
    )
}

function LabelsEditor({ promptId, version }: { promptId: string; version: PromptVersion }) {
    const setLabelsMutation = useSetPromptLabels()
    const [editing, setEditing] = useState(false)
    const [input, setInput] = useState('')
    const labels = version.labels ?? []

    const save = async (next: string[]) => {
        try {
            await setLabelsMutation.mutateAsync({
                promptId,
                version: version.version,
                labels: next,
            })
            toast.success('Labels updated')
        } catch {
            toast.error('Failed to update labels')
        }
    }

    return (
        <div className="flex items-center gap-1">
            {labels.map((label) => (
                <Badge
                    key={label}
                    variant="outline"
                    className="text-[10px] border-emerald-400/30 text-emerald-300 inline-flex items-center gap-1"
                >
                    {label}
                    <button
                        type="button"
                        onClick={() => void save(labels.filter((l) => l !== label))}
                        className="hover:text-rose-300"
                        title={`Remove ${label}`}
                    >
                        <X className="h-2.5 w-2.5" />
                    </button>
                </Badge>
            ))}
            {!labels.includes('production') && (
                <button
                    type="button"
                    onClick={() => void save([...labels, 'production'])}
                    className="inline-flex items-center gap-1 text-[11px] text-white/50 hover:text-emerald-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
                    title="Mark this version as production"
                >
                    <Tag className="h-3 w-3" /> production
                </button>
            )}
            {editing ? (
                <form
                    onSubmit={(e) => {
                        e.preventDefault()
                        const label = input.trim().toLowerCase()
                        if (label && !labels.includes(label)) void save([...labels, label])
                        setInput('')
                        setEditing(false)
                    }}
                    className="inline-flex"
                >
                    <input
                        autoFocus
                        value={input}
                        onChange={(e) => setInput(e.target.value)}
                        onBlur={() => setEditing(false)}
                        placeholder="label"
                        className="w-20 bg-brand-main-700/60 text-[11px] text-zinc-200 rounded px-1.5 py-0.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                    />
                </form>
            ) : (
                <button
                    type="button"
                    onClick={() => setEditing(true)}
                    className="p-0.5 rounded text-white/30 hover:text-white transition-colors"
                    title="Add label"
                >
                    <Plus className="h-3 w-3" />
                </button>
            )}
        </div>
    )
}

type NewVersionSheetProps = {
    open: boolean
    onOpenChange: (open: boolean) => void
    promptId: string
    baseVersion: PromptVersion | null
    nextVersion: number
}

function NewVersionSheet({ open, onOpenChange, promptId, baseVersion, nextVersion }: NewVersionSheetProps) {
    const createVersionMutation = useCreatePromptVersion()
    const [messages, setMessages] = useState<PromptMessageInput[] | null>(null)
    const [commitMessage, setCommitMessage] = useState('')

    // Seed the editor from the selected version when the sheet opens.
    const effective: PromptMessageInput[] =
        messages ??
        (baseVersion?.messages.map((m) => ({
            role: (m.role as PromptMessageInput['role']) || 'user',
            content: m.content,
        })) ?? [
            { role: 'system', content: '' },
            { role: 'user', content: '' },
        ])

    const update = (i: number, patch: Partial<PromptMessageInput>) =>
        setMessages(effective.map((m, idx) => (idx === i ? { ...m, ...patch } : m)))
    const remove = (i: number) => setMessages(effective.filter((_, idx) => idx !== i))
    const add = () => setMessages([...effective, { role: 'user', content: '' }])

    const reset = () => {
        setMessages(null)
        setCommitMessage('')
    }

    const submit = async (e: React.FormEvent) => {
        e.preventDefault()
        const nonEmpty = effective.filter((m) => m.content.trim())
        if (nonEmpty.length === 0) {
            toast.error('Add at least one message')
            return
        }
        try {
            await createVersionMutation.mutateAsync({
                promptId,
                messages: nonEmpty,
                config: baseVersion ? versionConfig(baseVersion) : undefined,
                commitMessage: commitMessage || undefined,
            })
            toast.success(`Version ${nextVersion} created`)
            reset()
            onOpenChange(false)
        } catch (err) {
            toast.error((err as Error)?.message ?? 'Failed to create version')
        }
    }

    return (
        <Sheet
            open={open}
            onOpenChange={(o) => {
                if (!o) reset()
                onOpenChange(o)
            }}
        >
            <SheetContent side="right" className="min-w-[480px]">
                <SheetHeader>
                    <SheetTitle>New Version (v{nextVersion})</SheetTitle>
                    <SheetDescription className="text-white/60 mt-1 text-xs">
                        {baseVersion
                            ? `Starting from v${baseVersion.version}. Versions are immutable once created.`
                            : 'Versions are immutable once created.'}
                    </SheetDescription>
                </SheetHeader>
                <SheetBody>
                    <form onSubmit={submit} className="space-y-4">
                        <div className="space-y-2">
                            {effective.map((m, i) => (
                                <div
                                    key={i}
                                    className="rounded border border-brand-main-600 bg-brand-main-800/40 p-2 space-y-1.5"
                                >
                                    <div className="flex items-center justify-between">
                                        <Select
                                            value={m.role}
                                            onValueChange={(role) =>
                                                update(i, { role: role as PromptMessageInput['role'] })
                                            }
                                        >
                                            <SelectTrigger className="h-6 w-28 bg-brand-main-700/60 border-brand-main-500 text-[11px]">
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className="bg-brand-main-900 border-brand-main-500">
                                                {(['system', 'user', 'assistant'] as const).map((r) => (
                                                    <SelectItem key={r} value={r} className="text-xs text-white/80">
                                                        {r}
                                                    </SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                        {effective.length > 1 && (
                                            <button
                                                type="button"
                                                onClick={() => remove(i)}
                                                className="p-0.5 rounded text-white/30 hover:text-rose-400 transition-colors"
                                                title="Remove message"
                                            >
                                                <X className="h-3 w-3" />
                                            </button>
                                        )}
                                    </div>
                                    <Textarea
                                        value={m.content}
                                        onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) =>
                                            update(i, { content: e.target.value })
                                        }
                                        rows={4}
                                        className="bg-brand-main-900 border-brand-main-600 text-white text-xs font-mono"
                                    />
                                </div>
                            ))}
                            <Button type="button" size="sm" variant="ghost" onClick={add}>
                                <Plus className="h-3 w-3 mr-1" /> Message
                            </Button>
                        </div>
                        <div className="space-y-2">
                            <Label htmlFor="commit-message" className="text-white font-medium">
                                Commit message
                            </Label>
                            <Input
                                id="commit-message"
                                placeholder="What changed?"
                                value={commitMessage}
                                onChange={(e) => setCommitMessage(e.target.value)}
                                className="bg-brand-main-900 border-brand-main-600 text-white h-8 text-sm"
                            />
                        </div>
                        <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={createVersionMutation.isPending}>
                                {createVersionMutation.isPending ? 'Creating...' : 'Create Version'}
                            </Button>
                        </div>
                    </form>
                </SheetBody>
            </SheetContent>
        </Sheet>
    )
}
