import { useState } from 'react'
import { Database, Download, FileUp } from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import { useDatasets, useDatasetItems, useCreateDatasetItemBatch } from '@/hooks/evaluations/use-datasets'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { Choice, hint, small } from '../config-panel/fields'
import { exportSuite, importSuite, MAX_CASES, newCase, newCheck, validateCase } from './cases'

export function SuiteFiles() {
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const suite = useExecutionStore((s) => s.suite)
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const [showDatasets, setShowDatasets] = useState(false)
    const [loaded, setLoaded] = useState<ReturnType<typeof importSuite>>()
    const [error, setError] = useState('')
    function download() {
        try {
            for (const test of suite) validateCase(test, nodes, edges)
            const text = exportSuite(suite, pins)
            importSuite(text, nodes, edges)
            const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }))
            const link = document.createElement('a')
            link.href = url
            link.download = 'studio-tests.json'
            link.click()
            setTimeout(() => URL.revokeObjectURL(url), 1000)
            setError('')
        } catch (e) { setError(e instanceof Error ? e.message : 'Export failed') }
    }
    async function load(file: File) {
        try {
            setLoaded(undefined)
            if (file.size > 4 << 20) throw new Error('File exceeds 4 MiB')
            setLoaded(importSuite(await file.text(), nodes, edges))
            setError('')
        } catch (e) { setError(e instanceof Error ? e.message : 'Import failed') }
    }
    return <div className="space-y-2 pt-2">
        <p className={hint}>Cases stay in this editor session. Export includes inputs, case variables, checks and pinned data. Remove sensitive values before sharing.</p>
        <div className="flex flex-wrap gap-1">
            <button type="button" className={small} onClick={download}><Download aria-hidden />Export</button>
            <label className={small + ' cursor-pointer focus-within:ring-2 focus-within:ring-[var(--es-focus)]'}>
                <FileUp aria-hidden />Import
                <input type="file" accept=".json,application/json" className="sr-only" onChange={(e) => {
                    const file = e.target.files?.[0]
                    if (file) void load(file)
                    e.target.value = ''
                }} />
            </label>
            <button type="button" className={small} onClick={() => setShowDatasets(!showDatasets)}><Database aria-hidden />Datasets</button>
        </div>
        {error && <p role="alert" className="text-xs text-danger">{error}</p>}
        {loaded && <div className="space-y-1.5">
            <p className={hint}>Replace this suite with {loaded.cases.length} cases and {Object.keys(loaded.pins).length} pins? Live calls will be turned off.</p>
            <button type="button" className={small} onClick={() => setLoaded(undefined)}>Cancel</button>
            <button type="button" className={small} onClick={() => {
                useExecutionStore.getState().replaceSuite(loaded.cases, 0, loaded.pins)
                setLoaded(undefined)
            }}>Replace suite</button>
        </div>}
        {showDatasets && <DatasetCases />}
    </div>
}

function DatasetCases() {
    const [id, setId] = useState('')
    const [confirm, setConfirm] = useState(false)
    const { data: datasets = [], isLoading, error } = useDatasets()
    const { data: rows = [], isFetching, error: itemsError } = useDatasetItems(id, MAX_CASES)
    const write = useCreateDatasetItemBatch()
    const suite = useExecutionStore((s) => s.suite)
    const n = suite.length === 1 && !suite[0].input && !suite[0].assertions.length && !suite[0].through && suite[0].variables === '{}' ? 0 : suite.length
    const count = Math.min(MAX_CASES - n, rows.length)
    function add() {
        const tests = rows.slice(0, count).map((row, i) => {
            const input = row.input ?? {}
            const target = row.expectedOutput
            const test = newCase(n + i + 1, Object.keys(input).length === 1 && typeof input.input === 'string' ? input.input : JSON.stringify(input))
            test.name = 'Example ' + (i + 1)
            if (target && Object.keys(target).length > 0) {
                test.assertions = [Object.keys(target).length === 1 && typeof target.output === 'string'
                    ? newCheck('equals', target.output) : newCheck('json', JSON.stringify(target))]
            }
            return test
        })
        useExecutionStore.getState().replaceSuite([...suite.slice(0, n), ...tests], n)
        toast.success('Added ' + tests.length + ' test cases')
    }
    async function save() {
        try {
            const items = suite.map((test) => {
                const equals = test.assertions.find((a) => a.kind === 'equals')
                return { input: { input: test.input }, ...(equals ? { expectedOutput: { output: equals.expected } } : {}) }
            })
            await write.mutateAsync({ datasetId: id, items })
            toast.success('Examples added to dataset')
            setConfirm(false)
        } catch (e) { toast.error(e instanceof Error ? e.message : 'Could not save examples') }
    }
    return <div className="space-y-2">
        <Choice label="Evaluation dataset" value={id} onChange={(next) => { setId(next); setConfirm(false) }}>
            <option value="">{isLoading ? 'Loading…' : 'Select a dataset'}</option>
            {datasets.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
        </Choice>
        {(error || itemsError) && <p role="alert" className="text-xs text-danger">{(error ?? itemsError)?.message}</p>}
        {id && <>
            <p className={hint}>Use up to 100 examples. Single input and output text fields become text checks. Other objects use JSON comparisons.</p>
            <div className="flex flex-wrap gap-1.5">
                <Button size="sm" variant="outline" disabled={!count || isFetching || write.isPending} onClick={add}>Add {count} cases</Button>
                <button className={small} type="button" onClick={() => setConfirm(!confirm)}>{confirm ? 'Cancel' : 'Save inputs to dataset'}</button>
            </div>
            {confirm && <>
                <p className={hint}>Append {suite.length} inputs and their first exact text expectations to this shared dataset. Existing examples stay in place.</p>
                <Button size="sm" onClick={save} disabled={write.isPending}>{write.isPending ? 'Saving…' : 'Append examples'}</Button>
            </>}
        </>}
    </div>
}
