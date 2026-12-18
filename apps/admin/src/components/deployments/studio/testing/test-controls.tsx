import { replayBlock } from '@/lib/replay-privacy'
import { useState } from 'react'
import { KeyRound, ShieldCheck, Trash2, Zap } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, Input } from '@everstack/ui/components'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { credentialKeys } from '../utils/request-auth'
import { cn } from '@/lib/utils'
import { hint, small } from '../config-panel/fields'

const { Popover, PopoverTrigger, PopoverContent } = ui

export function TestMode() {
    const [open, setOpen] = useState(false)
    const live = useExecutionStore((s) => s.live)
    const running = useExecutionStore((s) => s.isExecuting)
    const pins = useExecutionStore((s) => Object.keys(s.pinnedOutputs).length)
    const Mode = live ? Zap : ShieldCheck
    return <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
            <button type="button" disabled={running} className={cn(small, 'border border-[var(--es-edge)]', live && 'border-warning-border text-warning')}>
                <Mode aria-hidden />{live ? 'Live' : 'Isolated'}{pins ? ' · ' + pins + ' pinned' : ''}
            </button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-[min(20rem,90vw)] space-y-2 p-3">
            <p className="text-[13px] font-medium text-brand-main-100">{live ? 'Live calls enabled' : 'Isolated tests'}</p>
            <p className={hint}>Isolated tests use pinned data for external steps. They can read workflow state and skip delays.</p>
            <p className={hint}>Live tests can spend credits, run tools, send messages and change external data. Pins still apply. Neither mode commits workflow state or adds a run to history.</p>
            <Button size="sm" variant="outline" disabled={running} onClick={() => {
                useExecutionStore.getState().setLive(!live)
                setOpen(false)
            }}>{live ? 'Switch to isolated' : 'Enable live calls'}</Button>
        </PopoverContent>
    </Popover>
}

export function TestMetadata() {
    const metadata = useExecutionStore((s) => s.metadata)
    const update = useExecutionStore((s) => s.setMetadata)
    const running = useExecutionStore((s) => s.isExecuting)
    const [name, setName] = useState('')
    const [value, setValue] = useState('')
    const nodes = useStudioStore((s) => s.nodes)
    const missing = credentialKeys(nodes).filter((key) => !metadata[key])
    const count = Object.keys(metadata).length
    const next = { ...metadata, [name.trim()]: value }
    const over = Object.keys(next).length > 128 || new TextEncoder().encode(Object.entries(next).flat().join('')).length > 65536
    return <Popover onOpenChange={(open) => { if (!open) { setName(''); setValue('') } }}>
        <PopoverTrigger asChild>
            <button type="button" title="Headers and auth" aria-label="Headers and auth" disabled={running} className={small}>
                <KeyRound aria-hidden />{count || null}
            </button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-[min(21rem,90vw)] space-y-2 p-3">
            <p className="text-[13px] font-medium text-brand-main-100">Headers and auth</p>
            <p className={hint}>Applies to chat and all cases in this session. Steps can read these values through <code>$meta</code>. Use test credentials.</p>
            {!!missing.length && <div className="flex flex-wrap items-center gap-1">
                <span className={hint}>Referenced keys</span>
                {missing.map((key) => <button key={key} type="button" className={cn(small, 'max-w-full truncate font-mono')} onClick={() => setName(key)}>{key}</button>)}
            </div>}
            {Object.keys(metadata).map((key) => <div key={key} className="flex items-center justify-between gap-1">
                <code className="truncate text-xs text-brand-main-200">{key}</code>
                <QuietIconButton {...replayBlock} label={'Remove ' + key} icon={<Trash2 className="size-3.5" />} onClick={() => {
                    const next = { ...metadata }
                    delete next[key]
                    update(next)
                }} />
            </div>)}
            <Input className="h-8 text-xs" autoComplete="off" aria-label="Header name" placeholder="Authorization" value={name} onChange={(e) => setName(e.target.value)} />
            <Input className="h-8 text-xs" type="password" autoComplete="new-password" aria-label="Header value" placeholder="Value" value={value} onChange={(e) => setValue(e.target.value)} />
            {over && <p role="alert" className="text-xs text-danger">Test metadata supports up to 128 fields and 64 KiB.</p>}
            <Button size="sm" variant="outline" disabled={running || over || !name.trim() || !value} onClick={() => {
                update(next)
                setName('')
                setValue('')
            }}>{Object.hasOwn(metadata, name.trim()) ? 'Replace value' : 'Add header'}</Button>
        </PopoverContent>
    </Popover>
}
