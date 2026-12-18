import { useEffect, useRef, useState } from 'react'
import { FileUp } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { parseExamples, type Example } from './examples'
import { InputDetails } from './input-details'
import { inputPreview, readable } from './results'
import { evaluationErrorClass } from './evaluation-form'

export function DatasetFileImport({
  initialFile,
  onChange,
  busy,
}: {
  initialFile?: File
  onChange: (items: Example[]) => void
  busy: boolean
}) {
  const [file, setFile] = useState(initialFile)
  const [rows, setRows] = useState<Example[]>([])
  const [error, setError] = useState<string>()
  const [reading, setReading] = useState(false)
  const [drag, setDrag] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    let cancelled = false
    if (!file) return
    setError(undefined)
    setReading(true)
    setRows([])
    onChange([])
    void file
      .text()
      .then((text) => {
        if (cancelled) return
        const next = parseExamples(text, file.name)
        setRows(next)
        onChange(next)
      })
      .catch((err) => {
        if (!cancelled)
          setError(
            err instanceof Error ? err.message : 'Could not read this file.',
          )
      })
      .finally(() => {
        if (!cancelled) setReading(false)
      })
    return () => {
      cancelled = true
    }
  }, [file, onChange])

  return (
    <div className="space-y-4">
      <input
        type="file"
        accept=".json,.jsonl,.ndjson,.csv"
        hidden
        ref={input}
        onChange={(event) => {
          if (event.target.files?.[0]) setFile(event.target.files[0])
          event.target.value = ''
        }}
      />
      <button
        type="button"
        disabled={busy}
        onClick={() => input.current?.click()}
        onDragOver={(e) => {
          e.preventDefault()
          setDrag(true)
        }}
        onDragLeave={() => setDrag(false)}
        onDrop={(e) => {
          e.preventDefault()
          setDrag(false)
          if (!busy && e.dataTransfer.files[0]) setFile(e.dataTransfer.files[0])
        }}
        className={`flex w-full flex-col items-center gap-2 rounded-lg border border-dashed border-[var(--es-edge-strong)] p-6 text-[13px] text-brand-main-100 hover:bg-[var(--es-hover)] ${drag ? 'bg-[var(--es-hover)]' : ''}`}
      >
        <FileUp className="size-5 text-brand-main-400" />
        <span className="max-w-full truncate">
          {reading
            ? 'Reading file…'
            : (file?.name ?? 'Drop a file or choose one')}
        </span>
        <span className="text-xs text-brand-main-400">CSV, JSON or JSONL</span>
      </button>
      {error && (
        <p role="alert" className={evaluationErrorClass}>
          {error}
        </p>
      )}
      {rows.length ? (
        <>
          <p className="text-xs text-brand-main-300">
            {rows.length} ready to import
            {rows.length > 5 ? ' · Previewing the first 5' : ''}
          </p>
          <div className="divide-y divide-[var(--es-edge)] rounded-lg border border-[var(--es-edge)]">
            {rows.slice(0, 5).map((item, i) => (
              <div key={i} className="space-y-1 p-3 text-xs">
                <div className="line-clamp-3 whitespace-pre-wrap break-words text-brand-main-100">
                  {inputPreview(item.input)}
                </div>
                <InputDetails value={item.input} />
                <div className="line-clamp-2 whitespace-pre-wrap break-words text-brand-main-400">
                  {readable(item.expectedOutput) || 'No reference answer'}
                </div>
              </div>
            ))}
          </div>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => input.current?.click()}
          >
            Replace file
          </Button>
        </>
      ) : (
        <div className="space-y-2 text-xs leading-5 text-brand-main-300">
          <p>
            Each row needs an <code>input</code>. Include{' '}
            <code>expected_output</code> for a reference answer and{' '}
            <code>metadata</code> for additional fields.
          </p>
          <pre className="overflow-x-auto rounded-md bg-[var(--es-control-bg)] p-3 text-[11px]">
            {'input,expected_output\n"Capital of Australia?",Canberra'}
          </pre>
        </div>
      )}
    </div>
  )
}
