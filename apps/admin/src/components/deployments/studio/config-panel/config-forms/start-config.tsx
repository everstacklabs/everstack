import { BookOpen, Braces } from 'lucide-react'
import { useStudioStore } from '@/stores/studio-store'
import { MappedText, hint, small } from '../fields'
import type { StartConfig } from '../../types'

interface Props { config: StartConfig; onChange: (config: StartConfig) => void }

export function StartConfigForm({ config, onChange }: Props) {
    const open = useStudioStore((s) => s.openResources)
    return <div className="space-y-4">
        <MappedText label="System prompt" value={config.systemPrompt ?? ''} rows={4}
            onChange={(systemPrompt) => onChange({ ...config, systemPrompt })} placeholder="You are a helpful assistant." />
        <MappedText label="Input template" value={config.inputTemplate ?? ''} rows={3}
            onChange={(inputTemplate) => onChange({ ...config, inputTemplate })} placeholder="Pass the original message through" />
        <p className={hint}>The original message stays available as <code>$input</code>, including JSON paths such as <code>$input.order.id</code>.</p>
        <div className="flex flex-wrap items-center gap-2">
            <button className={small} type="button" onClick={() => open('variables')}><Braces aria-hidden />Variables · {Object.keys(config.variables ?? {}).length}</button>
            <button className={small} type="button" onClick={() => open('skills')}><BookOpen aria-hidden />Skills · {config.skills?.length ?? 0}</button>
        </div>
    </div>
}
