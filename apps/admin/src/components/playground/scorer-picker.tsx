import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ui } from '@everstack/ui'
import { Plus, X, Triangle, ClipboardCheck } from 'lucide-react'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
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

    const all = configs ?? []
    const selected = all.filter((c) => selectedIds.includes(c.id))

    const toggle = (id: string) => {
        setScorerConfigIds(
            selectedIds.includes(id)
                ? selectedIds.filter((x) => x !== id)
                : [...selectedIds, id],
        )
    }

    return (
        <div className="flex items-center gap-1.5">
            <Popover>
                <PopoverTrigger asChild>
                    <button type="button" className={QUIET_BUTTON}>
                        <Plus aria-hidden />
                        Scorer
                        {selected.length > 0 && (
                            <span className="font-mono text-[11px] tabular-nums text-brand-main-200">{selected.length}</span>
                        )}
                    </button>
                </PopoverTrigger>
                <PopoverContent align="end" sideOffset={6} className="w-64 p-1">
                    {all.length === 0 ? (
                        <ListEmpty compact icon={ClipboardCheck} title="No scorers">
                            Create a scorer to evaluate these results.
                        </ListEmpty>
                    ) : (
                        <div className="max-h-64 overflow-auto" {...replayMask}>
                            {all.map((c) => (
                                <label
                                    key={c.id}
                                    className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-[13px] text-brand-main-100 hover:bg-[var(--es-hover)]"
                                >
                                    <Checkbox
                                        checked={selectedIds.includes(c.id)}
                                        onCheckedChange={() => toggle(c.id)}
                                    />
                                    <Triangle className="size-3 shrink-0 text-brand-main-400" aria-hidden />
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
                    className="h-6 gap-1 rounded-[5px] border-transparent bg-[var(--es-control-bg)] pr-0.5 text-xs font-normal text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]"
                >
                    <span className="max-w-40 truncate" {...replayMask}>
                        {c.name}
                    </span>
                    <button
                        type="button"
                        onClick={() => toggle(c.id)}
                        className="grid size-5 place-items-center rounded text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                        aria-label="Remove scorer"
                    >
                        <X className="size-3" />
                    </button>
                </Badge>
            ))}
        </div>
    )
}
