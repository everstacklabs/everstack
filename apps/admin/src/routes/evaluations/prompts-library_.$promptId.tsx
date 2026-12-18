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
import { Button, Input, toast } from '@everstack/ui/components'
import { SkelBlock, SkelLine, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
  FileText,
  GitBranch,
  FlaskConical,
  GitCompare,
  Play,
  Tag,
  X,
} from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import {
  usePlaygroundStore,
  type PlaygroundRole,
} from '@/stores/playground-store'
import { useEvaluations } from '@/hooks/evaluations/use-evals'
import { ui } from '@everstack/ui'
import { PromptSheet } from '@/components/evaluations/prompt-new-version-sheet'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  PrimaryAction,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'

/** The raised panel the version list and the open version sit on. */
const PANEL =
  'border-[var(--es-edge)] first:border-r max-md:first:border-r-0 max-md:first:border-b'

/** A quiet neutral chip: tags, labels and message roles are information, not states. */
const CHIP =
  'rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[10px] font-medium text-brand-main-300'

const promptDetailSearchSchema = z.object({
  // Selected version, mirrored in the URL so the topbar can act on it.
  v: z.coerce.number().int().positive().optional().catch(undefined),
})

export const Route = createFileRoute('/evaluations/prompts-library_/$promptId')(
  {
    component: PromptDetailPage,
    validateSearch: promptDetailSearchSchema,
  },
)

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
  const {
    data: prompt,
    isLoading: promptLoading,
    error: promptError,
    refetch: reloadPrompt,
  } = usePrompt(promptId)
  const {
    data: versions,
    isLoading: versionsLoading,
    error: versionsError,
    refetch: reloadVersions,
  } = usePromptVersions(promptId)

  const setSelectedVersion = (version: number) =>
    void navigate({ search: (p) => ({ ...p, v: version }), replace: true })

  const sorted = versions ?? []
  const current = search.v
    ? (sorted.find((v) => v.version === search.v) ?? null)
    : (sorted[0] ?? null)
  const previous = current
    ? (sorted.find((v) => v.version < current.version) ?? null)
    : null

  const goTo = useNavigate()
  const { can } = usePermissions()
  const loadConversation = usePlaygroundStore((st) => st.stageConversation)
  const [editor, setEditor] = useState<
    { kind: 'version'; base: PromptVersion | null } | { kind: 'metadata' }
  >()
  const editable = prompt && !prompt.archivedAt && can('resource:edit')

  const openInPlayground = () => {
    if (!current) return
    const config = versionConfig(current)
    loadConversation({
      messages: current.messages.map((m) => ({
        role: (m.role as PlaygroundRole) || 'user',
        text: m.content,
      })),
      model: config.model,
      temperature: config.temperature,
      settings: {
        maxTokens: config.maxTokens,
        topP: config.topP,
        outputFormat: config.outputFormat,
        templating: config.templating,
      },
    })
    void goTo({ to: '/evaluations/playground' })
    toast.success(
      `Loaded ${prompt?.name ?? 'prompt'} v${current.version} into the playground`,
    )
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
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={openInPlayground}
          aria-label="Open in Playground"
        >
          <Play aria-hidden />
          <span className="max-md:hidden">Open in playground</span>
        </button>
      )}
      {current && can('resource:create') && (
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/new"
          search={{ prompt: promptId, promptVersion: current.version }}
        >
          <FlaskConical />
          Evaluate
        </Link>
      )}
      {editable && (
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={() => setEditor({ kind: 'metadata' })}
        >
          Details
        </button>
      )}
      {editable && (
        <PrimaryAction
          compact
          label="New version"
          className="h-7"
          onClick={() => setEditor({ kind: 'version', base: current })}
        />
      )}
      {editable && editor && (
        <PromptSheet
          editor={{ ...editor, prompt }}
          onClose={() => setEditor(undefined)}
          onSaved={(_, v) => {
            setEditor(undefined)
            if (v) setSelectedVersion(v)
          }}
        />
      )}
    </PageToolbar>
  )

  if (promptLoading || versionsLoading) {
    return (
      <div className="flex flex-col h-full w-full overflow-hidden">
        {toolbar}
        <div
          role="status"
          aria-label="Loading prompt"
          className="flex gap-3 flex-1 min-h-0"
        >
          <div
            className={cn(
              PANEL,
              'w-[260px] max-md:w-full max-md:max-h-36 shrink-0 overflow-hidden flex flex-col',
            )}
          >
            <div className="px-3 py-2 border-b border-[var(--es-edge)] text-sm font-medium text-brand-main-50">
              Versions
            </div>
            <SkelRows
              count={4}
              label="Loading versions"
              lead="none"
              lines={2}
              bare
              className="px-3 pt-3"
            />
          </div>
          <div
            className={cn(
              PANEL,
              'flex-1 min-w-0 overflow-hidden flex flex-col',
            )}
          >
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

  if (promptError || versionsError)
    return (
      <div className="flex h-full flex-col">
        {toolbar}
        <ListEmpty
          icon={FileText}
          title="Couldn’t load this prompt"
          action={
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                void reloadPrompt()
                void reloadVersions()
              }}
            >
              Try again
            </Button>
          }
        >
          {(promptError ?? versionsError)?.message}
        </ListEmpty>
      </div>
    )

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
    <div className="flex flex-col h-full w-full overflow-hidden">
      {toolbar}
      {prompt.archivedAt && (
        <div className="border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-300">
          Archived prompt. You can still inspect and compare its versions.
        </div>
      )}
      {search.v && !current && (
        <div className="px-4 py-2 text-xs text-warning" role="alert">
          Version {search.v} is unavailable. Pick a version from the list.
        </div>
      )}
      <LinkedEvaluations promptId={promptId} />
      {(prompt.tags?.length ?? 0) > 0 && (
        <div className="shrink-0 flex items-center gap-2 flex-wrap border-b border-[var(--es-edge)] px-4 py-2">
          {prompt.tags?.map((tag) => (
            <span key={tag} className={CHIP}>
              {tag}
            </span>
          ))}
        </div>
      )}

      {sorted.length === 0 ? (
        <ListEmpty icon={GitBranch} title="No versions yet">
          {editable
            ? 'Select New version to write the first messages, or save a conversation from Playground.'
            : 'The author has not saved any messages yet.'}
        </ListEmpty>
      ) : (
        <div className="flex flex-1 min-h-0 max-md:flex-col">
          {/* Version history */}
          <div
            className={cn(
              PANEL,
              'w-[260px] max-md:w-full max-md:max-h-36 shrink-0 overflow-hidden flex flex-col',
            )}
          >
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
            <div
              className={cn(
                PANEL,
                'flex-1 min-w-0 overflow-hidden flex flex-col',
              )}
            >
              <div className="px-3 py-2 border-b border-[var(--es-edge)] flex flex-wrap items-center gap-3">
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
                  {editable && (
                    <LabelsEditor
                      key={current.id}
                      promptId={promptId}
                      version={current}
                      owners={prompt.labels}
                    />
                  )}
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
                    <div className="px-2 py-1.5 text-xs font-mono text-brand-main-100 whitespace-pre-wrap break-words leading-relaxed">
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
  return (
    <span className="break-all text-[11px] font-mono text-brand-main-300">
      {parts.join(' · ')}
    </span>
  )
}

function LinkedEvaluations({ promptId }: { promptId: string }) {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  return gate.isBlocked ? null : <PromptEvaluations promptId={promptId} />
}

function PromptEvaluations({ promptId }: { promptId: string }) {
  const list = useEvaluations(undefined, promptId)
  const entries = list.data?.pages.flatMap((page) => page.evaluations) ?? []
  if (list.isError)
    return (
      <button
        type="button"
        className="shrink-0 px-4 py-2 text-left text-xs text-danger"
        onClick={() => void list.refetch()}
      >
        Couldn’t load linked evaluations. Retry
      </button>
    )
  if (!entries.length) return null
  return (
    <div className="flex shrink-0 items-center gap-3 overflow-x-auto whitespace-nowrap border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-300">
      Used in
      {entries.map((e) => (
        <Link
          key={e.id}
          to="/evaluations/$evaluationId"
          params={{ evaluationId: e.id }}
          className="text-brand-main-100 hover:underline"
        >
          {e.name}
          {typeof e.evalConfig?.prompt_version === 'number'
            ? ` · v${e.evalConfig.prompt_version}`
            : ''}
        </Link>
      ))}
      {list.hasNextPage && (
        <button
          type="button"
          className="underline"
          disabled={list.isFetchingNextPage}
          onClick={() => void list.fetchNextPage()}
        >
          Show more
        </button>
      )}
    </div>
  )
}

function LabelsEditor({
  promptId,
  version,
  owners,
}: {
  promptId: string
  version: PromptVersion
  owners: Record<string, number>
}) {
  const [open, setOpen] = useState(false)
  const [labels, setLabels] = useState<string[]>([])
  const [custom, setCustom] = useState('')
  const [error, setError] = useState('')
  const save = useSetPromptLabels()
  const add = (value: string) => {
    const label = value.trim()
    if (label && !labels.includes(label)) setLabels((prev) => [...prev, label])
    setCustom('')
  }
  const next =
    custom.trim() && !labels.includes(custom.trim())
      ? [...labels, custom.trim()]
      : labels
  const moves = next.filter(
    (label) =>
      Object.hasOwn(owners, label) && owners[label] !== version.version,
  )
  const remove = version.labels.filter((label) => !next.includes(label))
  async function publish() {
    try {
      await save.mutateAsync({
        promptId,
        version: version.version,
        labels: next,
      })
      setOpen(false)
      toast.success('Labels saved')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not save labels.')
    }
  }
  return (
    <ui.Dialog
      open={open}
      onOpenChange={(value) => {
        if (save.isPending) return
        if (value) {
          setLabels(version.labels)
          setCustom('')
          setError('')
        }
        setOpen(value)
      }}
    >
      <ui.DialogTrigger asChild>
        <Button variant="outline" size="xs">
          <Tag className="size-3" />
          Labels
        </Button>
      </ui.DialogTrigger>
      <ui.DialogContent className="max-w-md">
        <ui.DialogHeader>
          <ui.DialogTitle>Labels for v{version.version}</ui.DialogTitle>
          <ui.DialogDescription>
            Each label points to one version. Clients using the label will
            receive that version on their next lookup.
          </ui.DialogDescription>
        </ui.DialogHeader>
        {labels.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {labels.map((label) => (
              <button
                type="button"
                key={label}
                className={cn(
                  CHIP,
                  'inline-flex max-w-full items-center gap-1 text-xs',
                )}
                onClick={() => setLabels(labels.filter((l) => l !== label))}
              >
                <span className="sr-only">Remove </span>
                <span className="truncate">{label}</span>
                <X className="size-3" />
              </button>
            ))}
          </div>
        )}
        <div className="flex items-center gap-2">
          <Input
            aria-label="Label name"
            placeholder="Label name"
            value={custom}
            onChange={(e) => setCustom(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                add(custom)
              }
            }}
          />
          <Button
            type="button"
            variant="outline"
            disabled={!custom.trim()}
            onClick={() => add(custom)}
          >
            Add
          </Button>
        </div>
        <div className="flex max-h-32 flex-wrap gap-2 overflow-auto">
          {[...new Set(['production', 'staging', ...Object.keys(owners)])]
            .filter((l) => !labels.includes(l))
            .map((label) => (
              <button
                type="button"
                key={label}
                className="max-w-full truncate text-xs text-brand-main-200 hover:underline"
                onClick={() => add(label)}
              >
                + {label}
              </button>
            ))}
        </div>
        {(moves.length > 0 || remove.length > 0) && (
          <div className="space-y-1 break-words text-[13px] text-warning">
            {moves.map((l) => (
              <p key={l}>
                Move {l} from v{owners[l]} to v{version.version}.
              </p>
            ))}
            {remove.map((l) => (
              <p key={l}>Removing {l} will leave it unassigned.</p>
            ))}
          </div>
        )}
        {error && (
          <p role="alert" className="text-sm text-danger">
            {error}
          </p>
        )}
        <ui.DialogFooter>
          <Button
            variant="ghost"
            size="sm"
            disabled={save.isPending}
            onClick={() => setOpen(false)}
          >
            Cancel
          </Button>
          <Button
            size="sm"
            disabled={save.isPending}
            onClick={() => void publish()}
          >
            {save.isPending
              ? 'Saving…'
              : moves.length
                ? 'Move labels'
                : 'Save labels'}
          </Button>
        </ui.DialogFooter>
      </ui.DialogContent>
    </ui.Dialog>
  )
}
