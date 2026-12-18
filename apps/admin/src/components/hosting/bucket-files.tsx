import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import { useInfiniteQuery } from '@tanstack/react-query'
import { Download, FolderOpen, RefreshCw, Search, Trash2, X } from 'lucide-react'
import { replayBlock } from '@/lib/replay-privacy'
import {
  BucketError, deleteBucketFile, downloadBucketFile, listBucketFiles, validFileKey, type BucketFile,
} from '@/server/hosting-buckets'
import { bucketSize, fileCount } from './bucket-format'
import { BucketUploads } from './bucket-uploads'
import { Retry } from './detail-parts'
import { BucketEstimate, useHostingPrices } from './hosting-prices'
import { ProjectForm } from './project-forms'
import type { BucketView } from './project-bucket'
import type { useBucketChange } from './use-bucket-change'

export type FileProps = {
  view: BucketView
  input: RefObject<HTMLInputElement | null>
  change: ReturnType<typeof useBucketChange>
  canUpload: boolean
}

const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function saveFile(blob: Blob, key: string) {
  const link = document.createElement('a')
  const url = URL.createObjectURL(blob)
  link.href = url
  link.download = key.split('/').at(-1)!
  try {
    link.click()
  } finally {
    // Let the browser accept the download before releasing the local URL.
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}

function Usage({ view }: { view: BucketView }) {
  const { usage, limits } = view.bucket
  const book = useHostingPrices()
  return <div className="grid min-w-0 gap-1">
    <span className="text-[13px] text-brand-main-100 tabular-nums">
      {fileCount(usage.objects)} · {bucketSize(usage.bytes)} used
    </span>
    <BucketEstimate book={book} bytes={usage.bytes} />
    <span className="hd-meta">{bucketSize(limits.file_bytes)} per file · {fileCount(limits.bucket_objects)} per bucket</span>
    {!!usage.reserved_objects && <span className="hd-meta" role="status">
      {fileCount(usage.reserved_objects)} uploading · {bucketSize(usage.reserved_bytes)} reserved
    </span>}
    {!!usage.pending_removal_objects && <span className="hd-meta" role="status">
      {fileCount(usage.pending_removal_objects)} pending deletion · {bucketSize(usage.pending_removal_bytes)}
    </span>}
  </div>
}

export function BucketFiles({ view, change, input, canUpload }: FileProps) {
  const { access, project, onDenied } = view
  const { busy, run, write, clear, error } = change
  const [text, setText] = useState('')
  const [filter, setFilter] = useState({ name: '', version: 0 })
  const [selection, setSelection] = useState<BucketFile>()
  const [deleting, setDeleting] = useState<BucketFile[]>([])
  const [downloading, setDownloading] = useState<string>()
  const [notice, setNotice] = useState('')
  const trigger = useRef<HTMLButtonElement>(null)
  const search = useRef<HTMLInputElement>(null)
  const list = useInfiniteQuery({
    // Free text stays out of URLs, query keys and browser history.
    queryKey: [...view.queryKey, 'files', filter.version],
    queryFn: ({ signal, pageParam }) => listBucketFiles(view, filter.name, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: ({ next }, pages, _, cursors) => next && !cursors.includes(next) && pages.length < 200 ? next : undefined,
    gcTime: 0, retry: false,
  })
  const denied = list.error instanceof BucketError && list.error.reason === 'denied'
  useEffect(() => { if (denied) onDenied('read') }, [denied, onDenied])
  const entries = useMemo(() => {
    const items = list.data?.pages.flatMap((page) => page.files) ?? []
    // Pages can straddle a deletion and re-upload under the same name.
    // Do not offer actions on an ambiguous snapshot.
    if (new Set(items.map((file) => file.id)).size !== items.length ||
      new Set(items.map((file) => file.key)).size !== items.length) return null
    return items
  }, [list.data])
  const partial = list.isFetchNextPageError || (!!list.data?.pages.at(-1)?.next && !list.hasNextPage)
  const failed = list.isError && !list.isFetchNextPageError
  const rows = denied || failed || !entries ? [] : entries
  const pending = new Set(deleting.map((file) => file.id))
  const current = useRef(rows)
  useLayoutEffect(() => { current.current = rows }, [rows])
  const selected = selection && rows.find((file) => file.id === selection.id && file.key === selection.key &&
    file.sha256 === selection.sha256 && file.size_bytes === selection.size_bytes)
  useEffect(() => {
    if (selection && !selected && !busy) {
      setSelection(undefined)
      setNotice('The file list changed. Review it before deleting a file.')
    }
  }, [selection, selected, busy])

  if (denied) return null
  const invalid = !!text && !validFileKey(text)
  const apply = (name: string) => {
    setFilter(({ version }) => ({ name, version: version + 1 }))
    setText(name)
    setNotice('')
    clear()
  }
  function reload() {
    apply(filter.name)
    view.refreshDetail()
  }
  function download(entry: BucketFile) {
    void run(async (signal) => {
      setNotice('')
      setDownloading(entry.id)
      try {
        const body = await downloadBucketFile(view, entry, signal)
        if (signal.aborted) return
        if (!current.current.some((file) => file.id === entry.id && file.sha256 === entry.sha256 && file.key === entry.key)) {
          setNotice('The file changed. Refresh and try again.')
          return
        }
        saveFile(body, entry.key)
      } catch (failure) {
        if (failure instanceof BucketError) throw failure
        throw new BucketError('unavailable')
      } finally {
        if (!signal.aborted) setDownloading(undefined)
      }
    })
  }
  function remove(entry: BucketFile) {
    if (!access.deleteFiles) return
    void write(project.slug, async (signal) => {
      const others = deleting.filter(({ id }) => id !== entry.id)
      try {
        const result = await deleteBucketFile(view, entry.id, signal)
        if (signal.aborted) return
        setSelection(undefined)
        setDeleting(result.state === 'deleting' ? [...others, entry] : others)
        setNotice(result.state === 'deleted' ? 'File deleted.' : '')
      } catch (failure) {
        if (signal.aborted) return
        if (!(failure instanceof BucketError) || failure.reason !== 'missing') throw failure
        setSelection(undefined)
        setDeleting(others)
        setNotice('The original file is no longer available. Review the refreshed list.')
      }
    })
  }
  return (
    <div className="grid min-w-0 gap-3.5" {...replayBlock}>
      <div className="bucket-tools">
        <Usage view={view} />
        <form className="bucket-filter" onSubmit={(event) => {
          event.preventDefault()
          if (!invalid && !busy) apply(text)
        }}>
          <label>
            <Search aria-hidden size={14} />
            <input ref={search} type="search" value={text} disabled={busy} autoComplete="off" spellCheck={false}
              placeholder="Exact file name" aria-label="Exact file name" className="project-field" aria-invalid={invalid}
              onChange={(event) => setText(event.target.value)} />
          </label>
          <button className="hosting-control" disabled={busy || invalid}>Filter</button>
          <button type="button" className="hosting-control" onClick={reload} disabled={busy || list.isFetching}
            aria-label="Refresh files" title="Refresh files"><RefreshCw size={14} aria-hidden /></button>
        </form>
      </div>
      {invalid && <p role="alert" className="text-danger">Use the exact file name, including any folders.</p>}
      {filter.name && <div className="flex min-w-0 items-center gap-2">
        <span className="hd-meta">Showing <bdi className="font-mono wrap-anywhere whitespace-pre-wrap">{filter.name}</bdi></span>
        <button type="button" className="start-quiet shrink-0" disabled={busy}
          onClick={() => { apply(''); search.current?.focus() }}><X size={13} aria-hidden />Clear filter</button>
      </div>}
      {access.write && <BucketUploads view={view} change={change} input={input} canUpload={canUpload} />}
      {deleting.map((entry) => <div className="bucket-note" role="status" key={entry.id}>
        <span className="min-w-0 flex-1">Deletion pending for <bdi className="font-mono wrap-anywhere whitespace-pre-wrap">{entry.key}</bdi>.</span>
        <button className="hosting-control" type="button" disabled={busy}
          {...replayBlock} aria-label={'Retry deletion of ' + entry.key} onClick={() => remove(entry)}>Retry deletion</button>
      </div>)}
      {notice && <p role="status" className="hd-meta">{notice}</p>}
      {error && !selected && <Retry onRetry={reload}>{error.message}</Retry>}
      {list.isPending ? <div className="hd-box hd-empty" role="status">Loading files…</div> :
        failed ? <Retry onRetry={reload}>Couldn’t load files.</Retry> :
        !entries ? <Retry onRetry={reload}>The file list changed. Refresh it before continuing.</Retry> :
        !rows.length ? <div className="hd-box hd-empty" role="status">
          <FolderOpen size={20} aria-hidden />
          <span className="text-brand-main-100">{filter.name ? 'No file with this name.' : 'No files yet.'}</span>
          {!filter.name && canUpload && <span className="hd-meta">Upload a file to get started.</span>}
        </div> : <div className="hd-box">
          <table className="hd-table bucket-table" aria-label="Files">
            <thead><tr><th scope="col">Name</th><th scope="col">Size</th><th scope="col">Changed</th>
              <th scope="col"><span className="sr-only">Actions</span></th></tr></thead>
            <tbody>{rows.map((entry) => (
              <tr key={entry.id}>
                <td><bdi className="font-mono wrap-anywhere text-xs whitespace-pre-wrap">{entry.key}</bdi></td>
                <td>{bucketSize(entry.size_bytes)}</td>
                <td><time dateTime={entry.changed_at}>{date.format(new Date(entry.changed_at))}</time></td>
                <td><div className="flex justify-end gap-1">
                  <button className="hd-icon" type="button" {...replayBlock} aria-label={'Download ' + entry.key} title="Download"
                    disabled={busy || pending.has(entry.id)} onClick={() => download(entry)}>
                    <Download size={15} aria-hidden />
                  </button>
                  {(access.deleteFiles || view.member) && <button className="hd-icon" type="button" {...replayBlock} aria-label={'Delete ' + entry.key} title="Delete"
                    disabled={busy || !access.deleteFiles || pending.has(entry.id)} onClick={(event) => {
                      clear()
                      setNotice('')
                      trigger.current = event.currentTarget
                      setSelection(entry)
                    }}><Trash2 size={15} aria-hidden /></button>}
                </div></td>
              </tr>
            ))}</tbody>
          </table>
        </div>}
      {downloading && <p className="hd-meta" role="status">Downloading file…</p>}
      {entries && partial && <Retry onRetry={reload}>Only some files are shown. Refresh the list to start again.</Retry>}
      {entries && !failed && list.hasNextPage && <div className="flex items-center justify-between gap-2">
        <span className="hd-meta" role="status">Showing {fileCount(rows.length)}</span>
        <button type="button" className="hosting-control" disabled={busy || list.isFetching}
          onClick={() => void list.fetchNextPage()}>{list.isFetchingNextPage ? 'Loading…' : 'Load more'}</button>
      </div>}
      {selected && access.deleteFiles && <ProjectForm title="Delete file" submit="Delete file" danger
        description="This permanently deletes the selected file. You can’t undo this." trigger={trigger}
        onClose={() => { clear(); setSelection(undefined) }} busy={busy} error={error}
        onSubmit={() => remove(selected)} disabled={list.isFetching}>
        <p><bdi className="font-mono wrap-anywhere whitespace-pre-wrap">{selected.key}</bdi> · {bucketSize(selected.size_bytes)}</p>
      </ProjectForm>}
    </div>
  )
}
