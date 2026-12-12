import { ui } from '@everstack/ui'
import { Plus, MessageSquare, Workflow, Globe, Triangle } from 'lucide-react'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@everstack/utils/functions/cn'
import { usePlaygroundStore, type TaskType } from '@/stores/playground-store'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } = ui

const TYPES: {
    type: TaskType
    label: string
    hint: string
    icon: typeof Plus
    disabled?: boolean
}[] = [
    { type: 'prompt', label: 'Prompt', hint: 'Messages and a model', icon: MessageSquare },
    { type: 'workflow', label: 'Workflow', hint: 'Runs through workflow execution', icon: Workflow },
    { type: 'remote', label: 'Remote eval', hint: 'Needs a backend proxy', icon: Globe, disabled: true },
    { type: 'scorer', label: 'Scorer', hint: 'Column runner coming later', icon: Triangle, disabled: true },
]

/**
 * Adds a comparison task of any type. A task is any row-to-output transform
 * the grid can compare, not just a model variant, so the "+" opens a typed menu.
 */
export function AddTaskMenu() {
    const addTask = usePlaygroundStore((s) => s.addTask)
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button type="button" className={cn(QUIET_BUTTON, 'w-full')} title="Add a comparison task">
                    <Plus aria-hidden />
                    Add task
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" sideOffset={6} className="w-60">
                {TYPES.map(({ type, label, hint, icon: Icon, disabled }) => (
                    <DropdownMenuItem
                        key={type}
                        disabled={disabled}
                        onSelect={() => {
                            if (!disabled) addTask(type)
                        }}
                        className="flex items-start gap-2.5 py-2"
                    >
                        <Icon className="mt-0.5 size-4 shrink-0 text-brand-main-400" aria-hidden />
                        <span className="flex flex-col">
                            <span className="text-[13px] text-brand-main-50">{label}</span>
                            <span className="text-xs text-brand-main-400">{hint}</span>
                        </span>
                    </DropdownMenuItem>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    )
}
