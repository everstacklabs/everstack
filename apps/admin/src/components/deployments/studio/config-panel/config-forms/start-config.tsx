import { useRef } from 'react'
import { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import type { StartConfig } from '../../types'

const MUSTACHE_CHIPS = [
    { label: 'chatInput', expression: '{{input.chatInput}}' },
    { label: 'userId', expression: '{{input.userId}}' },
    { label: 'sessionId', expression: '{{input.sessionId}}' },
    { label: 'metadata', expression: '{{input.metadata}}' },
    { label: 'systemContext', expression: '{{input.systemContext}}' },
]

interface Props { config: StartConfig; onChange: (config: StartConfig) => void }

export function StartConfigForm({ config, onChange }: Props) {
    const inputTemplateRef = useRef<HTMLInputElement>(null)

    const appendChip = (expression: string) => {
        const current = config.inputTemplate ?? ''
        const el = inputTemplateRef.current
        if (el) {
            const start = el.selectionStart ?? current.length
            const end = el.selectionEnd ?? current.length
            const next = current.slice(0, start) + expression + current.slice(end)
            onChange({ ...config, inputTemplate: next })
            requestAnimationFrame(() => {
                const pos = start + expression.length
                el.setSelectionRange(pos, pos)
                el.focus()
            })
        } else {
            onChange({ ...config, inputTemplate: current + expression })
        }
    }

    return (
        <div className="space-y-4">
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Method</Label>
                <Select value={config.method} onValueChange={(v) => onChange({ ...config, method: v })}>
                    <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="GET">GET</SelectItem>
                        <SelectItem value="POST">POST</SelectItem>
                        <SelectItem value="PUT">PUT</SelectItem>
                        <SelectItem value="PATCH">PATCH</SelectItem>
                        <SelectItem value="DELETE">DELETE</SelectItem>
                    </SelectContent>
                </Select>
            </div>
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Path</Label>
                <Input value={config.path} onChange={(e) => onChange({ ...config, path: e.target.value })} className="bg-brand-main-700/50 border-brand-main-500 text-white" placeholder="/v1/chat/completions" />
            </div>
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">System Prompt</Label>
                <textarea
                    value={config.systemPrompt ?? ''}
                    onChange={(e) => onChange({ ...config, systemPrompt: e.target.value })}
                    className="w-full rounded-md bg-brand-main-700/50 border border-brand-main-500 text-white text-sm px-3 py-2 min-h-[80px] resize-y placeholder:text-brand-main-400 focus:outline-none focus:ring-2 focus:ring-brand-secondary-500"
                    placeholder="You are a helpful assistant..."
                />
            </div>
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Input Template</Label>
                <Input
                    ref={inputTemplateRef}
                    value={config.inputTemplate ?? ''}
                    onChange={(e) => onChange({ ...config, inputTemplate: e.target.value })}
                    className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    placeholder="{{input.chatInput}}"
                />
                <div className="flex flex-wrap gap-1.5 pt-1">
                    {MUSTACHE_CHIPS.map((chip) => (
                        <button
                            key={chip.expression}
                            type="button"
                            onClick={() => appendChip(chip.expression)}
                            className="rounded-md bg-brand-main-700 border border-brand-main-600 px-2 py-0.5 text-xs text-brand-main-300 hover:bg-brand-main-600 hover:text-white transition-colors"
                        >
                            {chip.expression}
                        </button>
                    ))}
                </div>
            </div>
        </div>
    )
}
