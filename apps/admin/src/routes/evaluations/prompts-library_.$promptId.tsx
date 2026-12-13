import { useState, type ReactNode } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
    usePrompt,
    usePromptVersions,
    useSetPromptLabels,
} from '@/hooks/evaluations/use-prompts'
import { versionConfig, type PromptVersion } from '@/server/prompts'
import { Button, toast } from '@everstack/ui/components'
import { SkelBlock, SkelLine, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { GitCompare, Play, Tag, X, FileText, GitBranch } from 'lucide-react'
import { usePlaygroundStore, type PlaygroundRole } from '@/stores/playground-store'
import { NewVersionSheet } from '@/components/evaluations/prompt-new-version-sheet'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, PrimaryAction, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'

/** The raised panel the version list and the open version sit on. */
const PANEL = 'es-raised rounded-[10px]'

/** A quiet neutral chip: tags, labels and message roles are information, not states. */
const CHIP = 'rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[10px] font-medium text-brand-main-300'

const promptDetailSearchSchema = z.object({
    // Selected version, mirrored in the URL so the topbar can act on it.
    v: z.coerce.number().optional(),
})

export const Route = createFileRoute('/evaluations/prompts-library_/$promptId')({
    component: PromptDetailPage,
    validateSearch: promptDetailSearchSchema,
})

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
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const { data: prompt, isLoading: promptLoading } = usePrompt(promptId)
    const { data: versions, isLoading: versionsLoading } = usePromptVersions(promptId)

    const setSelectedVersion = (version: number) =>
        void navigate({ search: (p) => ({ ...p, v: version }), replace: true })

    const sorted = versions ?? []
    const current =
        sorted.find((v) => v.version === search.v) ?? sorted[0] ?? null
    const previous = current
        ? sorted.find((v) => v.version < current.version) ?? null
        : null

    const goTo = useNavigate()
    const loadConversation = usePlaygroundStore((st) => st.loadConversation)
    const [newVersionOpen, setNewVersionOpen] = useState(false)

    const openInPlayground = () => {
        if (!current) return
        const config = versionConfig(current)
        loadConversation({
            messages: current.messages.map((m) => ({ role: (m.role as PlaygroundRole) || 'user', text: m.content })),
            model: config.model,
            temperature: config.temperature,
        })
        void goTo({ to: '/evaluations/playground' })
        toast.success(`Loaded ${prompt?.name ?? 'prompt'} v${current.version} into the playground`)
    }

    /**
     * The page's one row: back to Prompts, the prompt, and what to do with the
     * open version. Comparing lives on the version card (Diff vs vN).
     */
    const toolbar: ReactNode = (
        <PageToolbar>
            <div className="min-w-0 flex-1 basis-0">
                <DetailHeading
                    backTo="/evaluations/prompts-library"
                    backLabel="Prompts"
                    title={prompt?.name ?? (promptLoading ? '' : promptId)}
                    meta={prompt?.description || undefined}
                />
            </div>
            {current && (
                <button type="button" className={QUIET_BUTTON} onClick={openInPlayground}>
                    <Play aria-hidden />
                    <span className="max-md:hidden">Open in playground</span>
                </button>
            )}
            {prompt && <PrimaryAction label="New version" className="h-7" onClick={() => setNewVersionOpen(true)} />}
            {prompt && (
                <NewVersionSheet
                    open={newVersionOpen}
                    onOpenChange={setNewVersionOpen}
                    promptId={promptId}
                    baseVersion={current}
                    nextVersion={(prompt.latestVersion ?? 0) + 1}
                />
            )}
        </PageToolbar>
    )

    if (promptLoading || versionsLoading) {
        return (
            <div className="flex flex-col h-full w-full overflow-hidden p-4 gap-3">
                {toolbar}
                <div role="status" aria-label="Loading prompt" className="flex gap-3 flex-1 min-h-0">
                    <div className={cn(PANEL, 'w-[260px] shrink-0 overflow-hidden flex flex-col')}>
                        <div className="px-3 py-2 border-b border-[var(--es-edge)] text-sm font-medium text-brand-main-50">
                            Versions
                        </div>
                        <SkelRows count={4} label="Loading versions" lead="none" lines={2} bare className="px-3 pt-3" />
                    </div>
                    <div className={cn(PANEL, 'flex-1 min-w-0 overflow-hidden flex flex-col')}>
                        <div className="px-3 py-2.5 border-b border-[var(--es-edge)]">
                            <SkelLine className="w-24" />
                        </div>
                        <div className="p-3 space-y-2">
                            <SkelBlock className="h-20" />
                            <SkelBlock className="h-32" />
                        </div>
                    </div>
                </div>
            </div>
        )
    }

    if (!prompt) {
        return (
            <div className="flex flex-col h-full w-full overflow-hidden">
                {toolbar}
                <ListEmpty icon={FileText} title="Prompt not found">
                    This prompt does not exist or has been deleted.
                </ListEmpty>
            </div>
        )
    }

    return (
        <div className="flex flex-col h-full w-full overflow-hidden p-4 gap-3">
            {toolbar}
            {/* The description sits in the row; the tags stay here. */}
            {(prompt.tags?.length ?? 0) > 0 && (
                <div className="shrink-0 flex items-center gap-2 flex-wrap">
                    {prompt.tags?.map((tag) => (
                        <span key={tag} className={CHIP}>
                            {tag}
                        </span>
                    ))}
                </div>
            )}

            {sorted.length === 0 ? (
                <ListEmpty icon={GitBranch} title="No versions yet">
                    Create version 1 from the New version button above, or build the
                    conversation in the playground and save it to this prompt.
                </ListEmpty>
            ) : (
                <div className="flex gap-3 flex-1 min-h-0">
                    {/* Version history */}
                    <div className={cn(PANEL, 'w-[260px] shrink-0 overflow-hidden flex flex-col')}>
                        <div className="px-3 py-2 border-b border-[var(--es-edge)] text-sm font-medium text-brand-main-50">
                            Versions
                        </div>
                        <div className="flex-1 overflow-auto">
                            {sorted.map((v) => (
                                // A selectable row, not an action: it keeps its own element.
                                <button
                                    key={v.id}
                                    type="button"
                                    onClick={() => setSelectedVersion(v.version)}
                                    aria-pressed={current?.version === v.version}
                                    className={cn(
                                        'w-full text-left px-3 py-2 border-b border-[var(--es-edge)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--es-focus)]',
                                        current?.version === v.version && 'bg-[var(--es-press)]',
                                    )}
                                >
                                    <div className="flex items-center gap-2">
                                        <span className="text-xs font-mono text-brand-main-50">
                                            v{v.version}
                                        </span>
                                        {v.labels?.map((label) => (
                                            <span key={label} className={CHIP}>
                                                {label}
                                            </span>
                                        ))}
                                    </div>
                                    <div className="text-[11px] text-brand-main-300 truncate mt-0.5">
                                        {v.commitMessage || 'No commit message'}
                                    </div>
                                    <div className="text-[10px] text-brand-main-400 mt-0.5">
                                        {v.createdAt ? formatTimestamp(v.createdAt) : ''}
                                    </div>
                                </button>
                            ))}
                        </div>
                    </div>

                    {/* Version content */}
                    {current && (
                        <div className={cn(PANEL, 'flex-1 min-w-0 overflow-hidden flex flex-col')}>
                            <div className="px-3 py-2 border-b border-[var(--es-edge)] flex items-center gap-3">
                                <span className="text-sm font-medium text-brand-main-50">
                                    Version {current.version}
                                </span>
                                <ConfigSummary version={current} />
                                <div className="ml-auto flex items-center gap-2">
                                    {previous && (
                                        <Button asChild variant="outline" size="xs">
                                            <Link
                                                to="/evaluations/prompts-library/compare"
                                                search={{
                                                    lp: promptId,
                                                    lv: previous.version,
                                                    rp: promptId,
                                                    rv: current.version,
                                                }}
                                            >
                                                <GitCompare className="size-3" />
                                                Diff vs v{previous.version}
                                            </Link>
                                        </Button>
                                    )}
                                    <LabelsEditor promptId={promptId} version={current} />
                                </div>
                            </div>
                            <div className="flex-1 overflow-auto p-3 space-y-2">
                                {current.messages.map((m, i) => (
                                    <div
                                        key={`${current.id}-${i}`}
                                        className="rounded-md bg-[var(--es-control-bg)]"
                                    >
                                        <div className="px-2 pt-1.5">
                                            <span className={CHIP}>{m.role}</span>
                                        </div>
                                        <div className="px-2 py-1.5 text-xs font-mono text-brand-main-100 whitespace-pre-wrap leading-relaxed">
                                            {m.content}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        </div>
                    )}
                </div>
            )}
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
    return <span className="text-[10px] font-mono text-brand-main-400">{parts.join(' · ')}</span>
}

function LabelsEditor({ promptId, version }: { promptId: string; version: PromptVersion }) {
    const setLabelsMutation = useSetPromptLabels()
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
                <span key={label} className={cn(CHIP, 'inline-flex items-center gap-1 pr-0.5')}>
                    {label}
                    {/* The chip's own remove control, as on the shell's filter chips. */}
                    <button
                        type="button"
                        onClick={() => void save(labels.filter((l) => l !== label))}
                        className="grid size-4 place-items-center rounded text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                        aria-label="Remove label"
                    >
                        <X className="size-2.5" />
                    </button>
                </span>
            ))}
            {!labels.includes('production') && (
                <Button
                    variant="outline"
                    size="xs"
                    onClick={() => void save([...labels, 'production'])}
                    title="Mark this version as production"
                >
                    <Tag className="size-3" /> production
                </Button>
            )}
        </div>
    )
}
