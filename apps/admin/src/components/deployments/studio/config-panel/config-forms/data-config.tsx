import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import { Input } from '@everstack/ui/components'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import type { AutomationConfigs, Comparison, SwitchRule } from '../../types'
import { caption, Choice, Fields, hint, MappedText, NumberField, small, Toggle, TypedValue } from '../fields'

export type FormProps<K extends keyof AutomationConfigs> = {
    config: AutomationConfigs[K]
    onChange: (value: AutomationConfigs[K]) => void
}

const operators = {
    equals: 'Equals', notEquals: 'Does not equal', contains: 'Contains', startsWith: 'Starts with',
    endsWith: 'Ends with', gt: 'Greater than', gte: 'At least', lt: 'Less than', lte: 'At most',
    exists: 'Exists', missing: 'Is missing',
}

export function Condition({ config, onChange, item }: {
    config: Comparison
    onChange: (patch: Partial<Comparison>) => void
    item?: boolean
}) {
    return <div className="space-y-2">
        {!item && <MappedText label="Source" path value={config.source} onChange={(source) => onChange({ source })} placeholder="$input.priority" />}
        <Choice label="Condition" value={config.operator} onChange={(operator) => onChange({ operator, value: config.value === undefined ? '' : config.value })}>
            {Object.entries(operators).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </Choice>
        {!['exists', 'missing'].includes(config.operator) &&
            <TypedValue label="Compare with" value={config.value === undefined ? '' : config.value} onChange={(value) => onChange({ value })} item={item} />}
    </div>
}

export function SwitchForm({ config, onChange }: FormProps<'switch'>) {
    const cases = Array.isArray(config.cases) ? config.cases.filter((rule) => rule?.id) : []
    function update(index: number, patch: Partial<SwitchRule>) {
        onChange({ ...config, cases: cases.map((rule, i) => index === i ? { ...rule, ...patch } : rule) })
    }
    function move(index: number, by: number) {
        const next = [...cases]
        next.splice(index + by, 0, ...next.splice(index, 1))
        onChange({ ...config, cases: next })
    }
    return <div className="space-y-3">
        <p className={hint}>The first match wins. Connect Other for everything else.</p>
        {cases.map((rule, i) => <div key={rule.id} className="space-y-2 rounded-lg border border-[var(--es-edge)] p-3">
            <div className="flex items-center gap-1">
                <Input value={rule.label} aria-label={'Branch ' + (i + 1)} placeholder="Branch name" maxLength={32} className="h-8 min-w-0 flex-1 text-[13px]"
                    onChange={(e) => update(i, { label: e.target.value })} />
                <QuietIconButton label="Move rule up" disabled={i === 0} onClick={() => move(i, -1)} icon={<ArrowUp className="size-3.5" />} />
                <QuietIconButton label="Move rule down" disabled={i === cases.length - 1} onClick={() => move(i, 1)} icon={<ArrowDown className="size-3.5" />} />
                <QuietIconButton label="Delete rule" disabled={cases.length === 1} onClick={() => onChange({ ...config, cases: cases.filter((_, j) => j !== i) })} icon={<Trash2 className="size-3.5" />} />
            </div>
            <Condition config={rule} onChange={(patch) => update(i, patch)} />
        </div>)}
        {cases.length < 8 && <button type="button" className={small} onClick={() => onChange({ ...config, cases: [...cases, {
            id: 'case_' + crypto.randomUUID(), label: 'Case ' + (cases.length + 1),
            source: cases[0]?.source || '$input', operator: 'equals', value: '',
        }] })}><Plus aria-hidden />Add branch</button>}
    </div>
}

export function SetFieldsForm({ config, onChange }: FormProps<'setFields'>) {
    return <div className="space-y-3">
        <Fields variables label="Assignments" value={config.fields ?? {}} onChange={(fields) => onChange({ ...config, fields })} />
        <p className={hint}>Use a field as <code>$var.name</code> in later steps. All assignments read the same input. A single expression keeps its original type.</p>
    </div>
}

const listOperations = {
    filter: 'Filter by condition', map: 'Map each item', sort: 'Sort', unique: 'Remove duplicates',
    limit: 'Limit and offset', count: 'Count', sum: 'Sum', flatten: 'Flatten one level',
}

export function ItemsForm({ config, onChange }: FormProps<'items'>) {
    const update = (patch: Partial<typeof config>) => onChange({ ...config, ...patch })
    const op = config.operation
    return <div className="space-y-3">
        <MappedText label="Input list" value={config.source} onChange={(source) => update({ source })} path placeholder="$input.items" />
        <Choice label="Operation" value={op} onChange={(operation) => update({
            operation: operation as typeof op, limit: config.limit ?? 10,
            operator: config.operator ?? 'exists', fields: config.fields ?? { value: '{{$item}}', index: '{{$index}}' },
        })}>
            {Object.entries(listOperations).map(([key, title]) => <option value={key} key={key}>{title}</option>)}
        </Choice>
        {['filter', 'sort', 'unique', 'sum', 'flatten'].includes(op) && <MappedText plain label="Item field (optional)" value={config.field ?? ''}
            onChange={(field) => update({ field })} placeholder="price or order.total" />}
        {op === 'map' && <Fields item label="Output fields" value={config.fields ?? {}} onChange={(fields) => update({ fields })} />}
        {op === 'filter' && <Condition item config={{ source: config.source, operator: config.operator ?? 'exists', value: config.value }} onChange={update} />}
        {op === 'sort' && <Toggle label="Descending" checked={config.descending ?? false} onChange={(descending) => update({ descending })} />}
        {op === 'limit' && <div className="grid grid-cols-2 gap-2">
            <NumberField label="Offset" value={config.offset ?? 0} min={0} max={1000} onChange={(offset) => update({ offset })} />
            <NumberField label="Limit" value={config.limit ?? 10} min={1} max={1000} onChange={(limit) => update({ limit })} />
        </div>}
        <p className={hint}>Up to 1,000 items. Read the result from <code>{['count', 'sum'].includes(op) ? '$prev.value' : '$prev.items'}</code> and the count from <code>$prev.count</code>.</p>
    </div>
}

export function MergeForm({ config, onChange }: FormProps<'merge'>) {
    return <div className="space-y-3">
        <Choice label="Operation" value={config.operation} onChange={(operation) => onChange({ ...config, operation: operation as typeof config.operation })}>
            <option value="append">Append lists</option>
            <option value="zip">Pair by position</option>
            <option value="join">Match by key</option>
            <option value="object">Combine objects</option>
        </Choice>
        <MappedText label="Left source" path value={config.left} onChange={(left) => onChange({ ...config, left })} />
        <MappedText label="Right source" path value={config.right} onChange={(right) => onChange({ ...config, right })} />
        {config.operation === 'join' && <MappedText label="Shared key" plain value={config.field ?? ''} onChange={(field) => onChange({ ...config, field })} placeholder="customer.id" />}
        <p className={hint}>Both sources must be available on the current path. {{
            object: 'Right fields replace duplicates in $prev.value.',
            append: 'The combined list is available in $prev.items.',
            zip: 'Lists must have the same length. Each pair has left and right fields.',
            join: 'Right keys must be unique. Matching pairs appear in $prev.items.',
        }[config.operation]}</p>
    </div>
}

export function WaitForm({ config, onChange }: FormProps<'wait'>) {
    return <div className="space-y-2">
        <NumberField label="Delay in seconds" min={0.01} max={60} step={0.01} value={config.seconds} onChange={(seconds) => onChange({ ...config, seconds })} />
        <p className={hint}>Wait up to 60 seconds during live runs. Isolated tests skip the delay.</p>
    </div>
}

export function StopForm({ config, onChange }: FormProps<'stop'>) {
    return <label className="block space-y-1.5">
        <span className={caption}>Error message</span>
        <Input value={config.message} onChange={(e) => onChange({ ...config, message: e.target.value })} />
        <span className={hint}>This ends the run and discards pending workflow state changes.</span>
    </label>
}
