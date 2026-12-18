import { replayBlock } from '@/lib/replay-privacy'
import { useId, useLayoutEffect, useRef, useState } from 'react'
import { X } from 'lucide-react'
import { BucketError, uploadBucketFile, uploadRequestUsed, validFileKey, type Upload } from '@/server/hosting-buckets'
import type { FileProps } from './bucket-files'
import { bucketSize, fileCount } from './bucket-format'

type Draft = Upload & { problem?: string; locked?: boolean; pendingId?: string }

export function BucketUploads({ view, change, input, canUpload }: FileProps) {
  const [queue, setQueue] = useState<Draft[]>([])
  const [progress, setProgress] = useState<{ at: number; total: number; stage: string }>()
  const [message, setMessage] = useState('')
  const first = useRef<HTMLInputElement>(null)
  const { bucket, project } = view
  const { busy, write, clear } = change
  const group = useId()
  const counts = new Map<string, number>()
  for (const draft of queue) counts.set(draft.key, (counts.get(draft.key) ?? 0) + 1)
  const problems = queue.map(({ body, key, locked }) =>
    body.size > bucket.limits.file_bytes ? 'Use a file up to ' + bucketSize(bucket.limits.file_bytes) + '.' :
    !validFileKey(key) ? 'Use 1 to 512 UTF-8 bytes. Avoid empty folders, dot segments, backslashes, controls and encoded characters.' :
    counts.get(key)! > 1 ? 'Choose a different name for each file.' :
    !canUpload && !locked ? 'Uploads aren’t available right now.' : '')
  const ready = queue.length > 0 && !busy && !problems.some(Boolean) && bucket.state === 'ready' && view.item.state === 'ready'
  const retry = queue.some((row) => row.locked)
  const hasFiles = queue.length > 0
  useLayoutEffect(() => { if (hasFiles) first.current?.focus() }, [hasFiles])

  function send() {
    if (!ready) return
    void write(project.slug, async (signal) => {
      setMessage('')
      const remaining: Draft[] = []
      let completed = 0
      try {
        // Hash and send one immutable Blob at a time. Only this mounted form
        // holds unfinished requests. Never store file contents in Query data.
        for (const [index, draft] of queue.entries()) {
          signal.throwIfAborted()
          const step = { at: index, total: queue.length }
          setProgress({ ...step, stage: 'Checking' })
          try {
            const result = await uploadBucketFile(view, draft, signal,
              () => setProgress({ ...step, stage: 'Uploading' }))
            if (signal.aborted) return
            if (draft.pendingId && result.id !== draft.pendingId) throw new BucketError('unknown')
            if (result.state === 'verifying') {
              remaining.push({ ...draft, locked: true, pendingId: result.id,
                problem: 'Verification pending. Retry the same upload to check it.' })
            } else completed++
          } catch (failure) {
            if (signal.aborted) return
            const error = failure instanceof BucketError ? failure : new BucketError('unknown')
            if (error.reason === 'denied' || error.reason === 'missing') {
              setQueue([])
              throw error
            }
            if (error.code === 'request_used' && !draft.pendingId) {
              remaining.push({ key: draft.key, body: draft.body, requestId: crypto.randomUUID(), problem: uploadRequestUsed })
              continue
            }
            const locked = !!draft.pendingId || ['unknown', 'unavailable', 'pending', 'busy', 'throttled'].includes(error.code)
            remaining.push({ ...draft, problem: error.message, locked })
            if (error.code === 'quota' || error.code === 'throttled' || error.code === 'unavailable') {
              remaining.push(...queue.slice(index + 1))
              break
            }
          }
        }
        setQueue(remaining)
        if (completed) setMessage(fileCount(completed) + ' uploaded.')
      } finally {
        if (!signal.aborted) setProgress(undefined)
      }
    })
  }

  return <>
    <input ref={input} type="file" multiple hidden aria-label="Select files to upload" disabled={busy || !canUpload}
      onChange={(event) => {
        const files = Array.from(event.target.files ?? [])
        event.target.value = ''
        if (!files.length || busy || !canUpload) return
        clear()
        setMessage('')
        setQueue([...queue, ...files.map((body) => ({ body, key: body.name, requestId: crypto.randomUUID() }))])
      }} />
    {message && <p className="hd-meta" role="status">{message}</p>}
    {hasFiles && <form className="hd-box bucket-uploads" onSubmit={(event) => { event.preventDefault(); send() }}>
      <div>
        <h2 className="font-medium text-brand-main-50">Upload files</h2>
        <p className="hd-meta">Use a slash to include a folder. Existing files won’t be replaced.</p>
      </div>
      <fieldset disabled={busy} className="grid min-w-0 gap-2">
        {queue.map((draft, i) => (
          <div className="grid min-w-0 gap-1" key={i}>
            <div className="flex min-w-0 items-center gap-2">
              <input ref={i === 0 ? first : undefined} className="project-field flex-1" aria-label={'File name ' + (i + 1)}
                autoComplete="off" spellCheck={false} value={draft.key} readOnly={draft.locked}
                aria-invalid={!!problems[i]} aria-describedby={problems[i] || draft.problem ? group + '-' + i : undefined}
                onChange={(event) => {
                  if (draft.locked) return
                  const next = { key: event.target.value, body: draft.body, requestId: crypto.randomUUID() }
                  setQueue(queue.map((row) => row === draft ? next : row))
                }} />
              <span className="hd-meta shrink-0">{bucketSize(draft.body.size)}</span>
              <button className="hd-icon" type="button" {...replayBlock} aria-label={'Remove ' + draft.key + ' from uploads'}
                onClick={() => setQueue(queue.filter((row) => row !== draft))}><X size={14} aria-hidden /></button>
            </div>
            {(problems[i] || draft.problem) && <p className="text-xs text-brand-main-200" role="alert" id={group + '-' + i}>
              {problems[i] || draft.problem}</p>}
          </div>
        ))}
      </fieldset>
      {progress ? <div className="flex items-center gap-3" role="status">
        <progress aria-label="Files processed" max={progress.total} value={progress.at} />
        <span>{progress.stage} {progress.at + 1} of {progress.total}…</span>
      </div> : <div className="flex flex-wrap items-center justify-end gap-2">
        <button className="start-quiet" type="button" disabled={busy} onClick={() => setQueue([])}>Cancel</button>
        <button className="hosting-control" disabled={!ready}>
          {retry ? 'Retry same upload' : 'Upload ' + fileCount(queue.length)}
        </button>
      </div>}
    </form>}
  </>
}
