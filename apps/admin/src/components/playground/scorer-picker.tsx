import { ListEmpty } from '@/components/layout/shell/list-empty'
import { automatic } from '@/components/evaluations/outcomes'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Plus, X, Triangle, ClipboardCheck } from 'lucide-react'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { usePlaygroundStore } from '@/stores/playground-store'

const { Popover, PopoverTrigger, PopoverContent, Checkbox, Badge } = ui

/**
 * Attaches score configs to the playground grid. Every selected scorer runs
 * (via the synchronous ScoreOutput RPC) against each generated cell. Selected
 * scorers render as removable chips next to the trigger, matching the grid
 * toolbar in the reference design.
 */
export function ScorerPicker() {
  const { data: configs } = useScoreConfigs()
  const selectedIds = usePlaygroundStore((s) => s.scorerConfigIds)
  const setScorerConfigIds = usePlaygroundStore((s) => s.setScorerConfigIds)

  const all = configs?.filter(automatic) ?? []
  const selected = all.filter((c) => selectedIds.includes(c.id))

  const toggle = (id: string) => {
    setScorerConfigIds(
      selectedIds.includes(id)
        ? selectedIds.filter((x) => x !== id)
        : [...selectedIds, id],
    )
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <Popover>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="inline-flex items-center gap-1 rounded border border-brand-main-700 bg-brand-main-950/20 px-2 py-1 text-xs text-brand-main-200 transition-colors hover:border-[var(--es-edge-strong)] hover:text-brand-main-50"
          >
            <Plus className="h-3 w-3" />
            Scorer
            {selected.length > 0 && (
              <span className="ml-0.5 text-brand-main-50">
                {selected.length}
              </span>
            )}
          </button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-64 p-1">
          {all.length === 0 ? (
            <ListEmpty
              compact
              icon={ClipboardCheck}
              title="No automated scorers"
            >
              <Link
                to="/evaluations/score-configs/new"
                className="underline underline-offset-4"
              >
                Create a scorer
              </Link>
            </ListEmpty>
          ) : (
            <div className="max-h-64 overflow-auto">
              {all.map((c) => (
                <label
                  key={c.id}
                  className="flex items-center gap-2 rounded px-2 py-1.5 text-xs text-brand-main-100 hover:bg-brand-main-800/60 cursor-pointer"
                >
                  <Checkbox
                    checked={selectedIds.includes(c.id)}
                    onCheckedChange={() => toggle(c.id)}
                  />
                  <Triangle className="h-3 w-3 text-brand-main-50 shrink-0" />
                  <span className="truncate">{c.name}</span>
                </label>
              ))}
            </div>
          )}
        </PopoverContent>
      </Popover>

      {selected.map((c) => (
        <Badge
          key={c.id}
          variant="outline"
          className="gap-1 border-[var(--es-selected-border)] bg-transparent text-brand-main-50 text-[11px]"
        >
          {c.name}
          <button
            type="button"
            onClick={() => toggle(c.id)}
            className="hover:text-brand-main-50 light:hover:text-black"
            aria-label="Remove scorer"
          >
            <X className="h-2.5 w-2.5" />
          </button>
        </Badge>
      ))}
    </div>
  )
}
