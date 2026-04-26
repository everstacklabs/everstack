import { lazy, Suspense } from 'react'
import { useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { isSandboxRunning } from './lifecycle'

// Lazy-load xterm to save ~200KB from the main bundle
const XTerminal = lazy(() => import('./shell-terminal').then((mod) => ({ default: mod.ShellTerminal })))

export function ShellTab() {
    const { instances, activeSessionId } = useSandboxContext()
    const runningInstances = instances.filter(isSandboxRunning)

    return (
        <div className="flex flex-col h-full">
            {/* Session selector */}
            <div className="flex items-center gap-3 px-4 py-2 border-b border-brand-main-600">
                <SandboxSessionPicker />
            </div>

            {/* Terminal */}
            <div className="flex-1 min-h-0 overflow-hidden">
                {activeSessionId ? (
                    <Suspense fallback={<div className="flex items-center justify-center h-full"><Loader loaderText="Loading terminal..." /></div>}>
                        <XTerminal image={runningInstances.find((i) => i.sessionId === activeSessionId)?.image ?? ''} sessionId={activeSessionId} />
                    </Suspense>
                ) : (
                    <div className="flex flex-col items-center justify-center h-full pb-16">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:command-line" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white mb-2">No session selected</h3>
                        <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed">
                            Select a running sandbox session to open a shell.
                        </p>
                    </div>
                )}
            </div>
        </div>
    )
}
