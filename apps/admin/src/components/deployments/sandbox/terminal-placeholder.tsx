import { SkelLine } from '@everstack/ui/rows'

/** Stands in for the prompt while the terminal loads: the frame is real, only the output is a placeholder. */
export function TerminalPlaceholder() {
    return (
        <div role="status" aria-label="Opening the shell" className="absolute inset-x-5 top-3 space-y-3 pt-1">
            <SkelLine className="h-2 w-56" />
            <SkelLine className="h-2 w-80 opacity-70" />
            <SkelLine className="h-2 w-40" />
        </div>
    )
}
