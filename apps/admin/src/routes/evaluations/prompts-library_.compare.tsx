import { useMemo, type ReactNode } from 'react'
import { usePermissions } from '@/hooks/auth'
import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { SkelBlock, SkelRows } from '@everstack/ui/rows'
import { ArrowLeftRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { usePrompts, usePromptVersions } from '@/hooks/evaluations/use-prompts'
import { versionConfig, type PromptVersion } from '@/server/prompts'
import { diffWords, type DiffOp } from '@/lib/diff'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

const compareSearchSchema = z.object({
  lp: z.string().optional(), // left prompt id
  lv: z.coerce.number().optional(), // left version
  rp: z.string().optional(), // right prompt id
  rv: z.coerce.number().optional(), // right version
})

export const Route = createFileRoute('/evaluations/prompts-library_/compare')({
  component: PromptComparePage,
  validateSearch: compareSearchSchema,
})

/** A quiet neutral chip: a message's role is information, not a state. */
const CHIP =
  'rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[10px] font-medium text-brand-main-300'

/**
 * A titled section card, as on the settings pages: the title sits above a
 * raised card, with an optional note at the right of the title line.
 */
function Section({
  title,
  aside,
  children,
}: {
  title: string
  aside?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="min-w-0">
      <div className="mb-2.5 flex h-8 items-center justify-between gap-3">
        <h2 className="text-[13px] font-medium text-brand-main-200">{title}</h2>
        {aside}
      </div>
      <div className="es-raised rounded-[10px] px-4 py-3">{children}</div>
    </section>
  )
}

function PromptComparePage() {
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

  return <PromptCompareContent />
}

function PromptCompareContent() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { data: prompts, error: promptsError } = usePrompts()

  const { data: leftVersions, error: leftError } = usePromptVersions(
    search.lp ?? '',
  )
  const { data: rightVersions, error: rightError } = usePromptVersions(
    search.rp ?? '',
  )

  const left = pickVersion(leftVersions, search.lv)
  const right = pickVersion(rightVersions, search.rv)

  const both = Boolean(search.lp && search.rp)

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      {/* One row: back to Prompts, and swapping sides once both are picked. */}
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/prompts-library"
            backLabel="Prompts"
            title="Compare"
          />
        </div>
        {both && (
          <button
            type="button"
            className={QUIET_BUTTON}
            aria-label="Swap sides"
            onClick={() =>
              navigate({
                search: (p) => ({
                  ...p,
                  lp: p.rp,
                  lv: p.rv,
                  rp: p.lp,
                  rv: p.lv,
                }),
                replace: true,
              })
            }
          >
            <ArrowLeftRight aria-hidden />
            <span className="max-md:hidden">Swap sides</span>
          </button>
        )}
      </PageToolbar>
      {/* Selectors */}
      <div className="shrink-0 px-4 py-2 border-b border-[var(--es-edge)] grid grid-cols-2 max-md:grid-cols-1 gap-3">
        <SideSelector
          label="A"
          prompts={prompts}
          promptId={search.lp}
          versions={leftVersions}
          version={left?.version}
          onPrompt={(lp) =>
            navigate({
              search: (p) => ({ ...p, lp, lv: undefined }),
              replace: true,
            })
          }
          onVersion={(lv) =>
            navigate({ search: (p) => ({ ...p, lv }), replace: true })
          }
        />
        <SideSelector
          label="B"
          prompts={prompts}
          promptId={search.rp}
          versions={rightVersions}
          version={right?.version}
          onPrompt={(rp) =>
            navigate({
              search: (p) => ({ ...p, rp, rv: undefined }),
              replace: true,
            })
          }
          onVersion={(rv) =>
            navigate({ search: (p) => ({ ...p, rv }), replace: true })
          }
        />
      </div>

      {promptsError || leftError || rightError ? (
        <ListEmpty icon="lucide:file-text" title="Couldn’t load the versions">
          {(promptsError ?? leftError ?? rightError)?.message}
        </ListEmpty>
      ) : !both ? (
        <ListEmpty
          icon="lucide:git-compare"
          title="Pick a prompt version on each side"
        >
          See the messages side by side with a word diff, and how the config
          changed.
        </ListEmpty>
      ) : !leftVersions || !rightVersions ? (
        <div
          role="status"
          aria-label="Loading versions"
          className="flex-1 min-h-0 overflow-auto p-4 space-y-4"
        >
          <Section title="Config">
            <SkelRows
              count={4}
              label="Loading config"
              lead="none"
              lines={1}
              meta
              bare
            />
          </Section>
          <Section title="Messages">
            <div className="grid grid-cols-2 gap-2">
              <SkelBlock className="h-24" />
              <SkelBlock className="h-24" />
            </div>
          </Section>
        </div>
      ) : !left || !right ? (
        <ListEmpty icon="lucide:git-branch" title="Version unavailable">
          Choose an available version on each side.
        </ListEmpty>
      ) : (
        <div className="flex-1 min-h-0 overflow-auto p-4 space-y-4">
          <ConfigDiff left={left} right={right} />
          <MessagesDiff left={left} right={right} />
        </div>
      )}
    </div>
  )
}

function pickVersion(
  versions: PromptVersion[] | undefined,
  version?: number,
): PromptVersion | null {
  if (!versions || versions.length === 0) return null
  if (version !== undefined) {
    return versions.find((v) => v.version === version) ?? null
  }
  return versions[0]
}

type SideSelectorProps = {
  label: string
  prompts: ReturnType<typeof usePrompts>['data']
  promptId?: string
  versions: PromptVersion[] | undefined
  version?: number
  onPrompt: (id: string) => void
  onVersion: (version: number) => void
}

function SideSelector({
  label,
  prompts,
  promptId,
  versions,
  version,
  onPrompt,
  onVersion,
}: SideSelectorProps) {
  const { can } = usePermissions()
  return (
    <div className="flex items-center gap-2">
      <span className="text-xs font-mono shrink-0 text-brand-main-300">
        {label}
      </span>
      <Select
        value={promptId ?? ''}
        onValueChange={(value) => {
          if (value) onPrompt(value)
        }}
      >
        <SelectTrigger className="h-7 min-w-0 flex-1 text-xs">
          <SelectValue placeholder="Select a prompt" />
        </SelectTrigger>
        <SelectContent>
          {(prompts ?? []).map((p) => (
            <SelectItem
              key={p.id}
              value={p.id}
              className="text-xs text-brand-main-100"
            >
              {p.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Select
        value={version !== undefined ? String(version) : ''}
        onValueChange={(v) => {
          if (v) onVersion(Number(v))
        }}
        disabled={!versions || versions.length === 0}
      >
        <SelectTrigger className="h-7 w-24 text-xs">
          <SelectValue placeholder="version" />
        </SelectTrigger>
        <SelectContent>
          {(versions ?? []).map((v) => (
            <SelectItem
              key={v.id}
              value={String(v.version)}
              className="text-xs text-brand-main-100"
            >
              v{v.version}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {promptId && version && can('resource:create') && (
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/new"
          search={{ prompt: promptId, promptVersion: version }}
        >
          Evaluate
        </Link>
      )}
    </div>
  )
}

function ConfigDiff({
  left,
  right,
}: {
  left: PromptVersion
  right: PromptVersion
}) {
  const a = versionConfig(left)
  const b = versionConfig(right)
  const rows: Array<{ k: string; av: string; bv: string }> = [
    {
      k: 'Variables',
      av: a.templating ?? 'mustache',
      bv: b.templating ?? 'mustache',
    },
    { k: 'Output', av: a.outputFormat ?? 'text', bv: b.outputFormat ?? 'text' },
    { k: 'Model', av: a.model ?? '-', bv: b.model ?? '-' },
    { k: 'Temperature', av: fmt(a.temperature), bv: fmt(b.temperature) },
    { k: 'Top P', av: fmt(a.topP), bv: fmt(b.topP) },
    { k: 'Max tokens', av: fmt(a.maxTokens), bv: fmt(b.maxTokens) },
  ]
  return (
    <Section title="Config">
      <table className="w-full table-fixed break-words text-xs">
        <tbody>
          {rows.map((r) => {
            const differs = r.av !== r.bv
            return (
              <tr
                key={r.k}
                className="border-b border-[var(--es-edge)] last:border-0"
              >
                <td className="py-1.5 pr-3 text-brand-main-400 w-32">{r.k}</td>
                <td
                  className={cn(
                    'py-1.5 px-3 font-mono',
                    differs ? 'text-danger' : 'text-brand-main-100',
                  )}
                >
                  {r.av}
                </td>
                <td
                  className={cn(
                    'py-1.5 px-3 font-mono',
                    differs ? 'text-success' : 'text-brand-main-100',
                  )}
                >
                  {r.bv}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </Section>
  )
}

function fmt(v?: number): string {
  return v === undefined ? '-' : String(v)
}

function MessagesDiff({
  left,
  right,
}: {
  left: PromptVersion
  right: PromptVersion
}) {
  const count = Math.max(left.messages.length, right.messages.length)
  const rows = Array.from({ length: count }, (_, i) => i)
  return (
    <Section
      title="Messages"
      aside={
        <span className="text-[11px] text-brand-main-400">
          <span className="text-danger">removed</span> ·{' '}
          <span className="text-success">added</span>
        </span>
      }
    >
      <div className="space-y-2">
        {rows.map((i) => (
          <MessageRow
            key={i}
            left={left.messages[i]}
            right={right.messages[i]}
          />
        ))}
      </div>
    </Section>
  )
}

function MessageRow({
  left,
  right,
}: {
  left?: { role: string; content: string }
  right?: { role: string; content: string }
}) {
  const ops = useMemo(
    () => diffWords(left?.content ?? '', right?.content ?? ''),
    [left?.content, right?.content],
  )
  return (
    <div className="grid grid-cols-2 gap-2">
      <DiffPane role={left?.role} ops={ops} side="left" missing={!left} />
      <DiffPane role={right?.role} ops={ops} side="right" missing={!right} />
    </div>
  )
}

function DiffPane({
  role,
  ops,
  side,
  missing,
}: {
  role?: string
  ops: DiffOp[]
  side: 'left' | 'right'
  missing: boolean
}) {
  return (
    <div className="rounded-md bg-[var(--es-control-bg)]">
      <div className="px-2 pt-1.5">
        <span className={CHIP}>{role ?? '(none)'}</span>
      </div>
      <div className="px-2 py-1.5 text-xs font-mono whitespace-pre-wrap leading-relaxed">
        {missing ? (
          <span className="text-brand-main-450">(no message)</span>
        ) : (
          ops.map((op, i) => {
            if (side === 'left' && op.type === 'insert') return null
            if (side === 'right' && op.type === 'delete') return null
            return (
              <span
                key={i}
                className={cn(
                  op.type === 'delete' &&
                    'bg-danger-surface-strong text-danger line-through',
                  op.type === 'insert' &&
                    'bg-success-surface-strong text-success',
                  op.type === 'equal' && 'text-brand-main-100',
                )}
              >
                {op.value}
              </span>
            )
          })
        )}
      </div>
    </div>
  )
}
