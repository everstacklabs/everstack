import { ExecutionMode } from '@/server/functions'
import { cn } from '@everstack/utils/functions/cn'

/** How a function runs, in a word. */
export function functionModeLabel(mode: ExecutionMode): string {
    switch (mode) {
        case ExecutionMode.WEBHOOK:
            return 'Webhook'
        case ExecutionMode.PROXY:
            return 'Proxy'
        case ExecutionMode.ISOLATED:
            return 'Isolated'
        default:
            return 'Unknown'
    }
}

interface FunctionModeBadgeProps {
    mode: ExecutionMode
    className?: string
}

/** The mode is a fact, not a state to act on, so it reads as quiet text. */
export function FunctionModeBadge({ mode, className }: FunctionModeBadgeProps) {
    return <span className={cn('whitespace-nowrap text-brand-main-200', className)}>{functionModeLabel(mode)}</span>
}
