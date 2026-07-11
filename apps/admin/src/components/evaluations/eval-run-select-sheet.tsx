import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { GitCompare } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { useEvalRuns } from '@/hooks/evaluations/use-evals'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Sheet,
    SheetBody,
    SheetContent,
    SheetDescription,
    SheetHeader,
    SheetTitle,
} = ui

type CompareRunsButtonProps = {
    /** Pre-checked run ids when the sheet opens (e.g. the current comparison). */
    initialRunIds?: string[]
    label?: string
    variant?: string
}

/**
 * Topbar control: pick two or more eval runs and open the comparison view.
 * Shared by the runs list ("Compare") and the compare page ("Edit selection").
 */
export function CompareRunsButton({
    initialRunIds = [],
    label = 'Compare',
    variant = 'outline',
}: CompareRunsButtonProps) {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const navigate = useNavigate()
    const { data: runs } = useEvalRuns()
    const [open, setOpen] = useState(false)
    const [selected, setSelected] = useState<string[]>(initialRunIds)

    if (gate.isBlocked) return null

    const toggle = (id: string) =>
        setSelected((prev) =>
            prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
        )

    const go = () => {
        if (selected.length < 2) {
            toast.error('Pick at least two runs to compare')
            return
        }
        void navigate({
            to: '/evaluations/runs/compare',
            search: { runs: selected.join(',') },
        })
        setOpen(false)
    }

    return (
        <>
            <Button
                variant={variant}
                onClick={() => {
                    setSelected(initialRunIds)
                    setOpen(true)
                }}
            >
                <GitCompare className="h-3.5 w-3.5 mr-1.5" />
                {label}
            </Button>
            <Sheet open={open} onOpenChange={setOpen}>
                <SheetContent side="right" className="min-w-[460px]">
                    <SheetHeader>
                        <SheetTitle>Compare Eval Runs</SheetTitle>
                        <SheetDescription className="text-white/60 mt-1 text-xs light:text-black/60">
                            Select two or more runs to compare scores side by side.
                        </SheetDescription>
                    </SheetHeader>
                    <SheetBody>
                        {!runs || runs.length === 0 ? (
                            <p className="text-xs text-white/50 light:text-black/50">No eval runs yet.</p>
                        ) : (
                            <div className="space-y-1.5">
                                {runs.map((run) => {
                                    const checked = selected.includes(run.id)
                                    return (
                                        <button
                                            key={run.id}
                                            type="button"
                                            onClick={() => toggle(run.id)}
                                            className={cn(
                                                'w-full text-left rounded border px-3 py-2 transition-colors flex items-center gap-3',
                                            )}
                                        >
                                            <input
                                                type="checkbox"
                                                checked={checked}
                                                readOnly
                                                className="rounded border-brand-main-600 pointer-events-none"
                                            />
                                            <span className="min-w-0 flex-1">
                                                <span className="block text-xs font-medium text-brand-secondary-100 truncate">
                                                    {run.name}
                                                </span>
                                                <span className="block text-[10px] text-white/40 mt-0.5 light:text-black/40">
                                                    {(run as { status?: string }).status ?? 'unknown'}
                                                    {run.createdAt
                                                        ? ` · ${formatTimestamp(run.createdAt)}`
                                                        : ''}
                                                </span>
                                            </span>
                                        </button>
                                    )
                                })}
                            </div>
                        )}
                        <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                            <Button variant="outline" onClick={() => setOpen(false)}>
                                Cancel
                            </Button>
                            <Button onClick={go} disabled={selected.length < 2}>
                                Compare {selected.length > 0 ? `(${selected.length})` : ''}
                            </Button>
                        </div>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}
