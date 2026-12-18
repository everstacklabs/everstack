import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { FolderOpen, Lock, RefreshCw, Upload } from 'lucide-react'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { BucketError, deleteBucket, readBucket, type Bucket, type BucketScope } from '@/server/hosting-buckets'
import { bucketAccess } from '@/server/hosting-policy'
import type { BucketComponent, Project } from '@/server/hosting-projects'
import { BucketFiles } from './bucket-files'
import { bucketSize, fileCount } from './bucket-format'
import { DetailMessage, DetailTabs, StateDot } from './detail-parts'
import { bucketTarget } from './hosting-search'
import { ProjectForm } from './project-forms'
import { emptyHosting, usePublishDetail, type serviceProject } from './project-navigation'
import { ReadOnlyBar, ServiceFrame } from './service-frame'
import { ServiceSettings } from './service-settings'
import { useBucketChange } from './use-bucket-change'
import './bucket.css'

type Props = { project: ReturnType<typeof serviceProject>; item: BucketComponent; settings: boolean }
export type BucketView = BucketScope & {
  bucket: Bucket
  access: ReturnType<typeof bucketAccess>
  member: boolean
  queryKey: readonly unknown[]
  refreshDetail: () => void
  onDenied: (source: 'read' | 'action') => void
  onClosing: () => void
}

export function ProjectBucket({ project, item, settings }: Props) {
  const key = useHostingKey()
  const client = useQueryClient()
  const { service } = project
  const scope = { project: service.environment.project, item }
  const access = bucketAccess(service.caps)
  const queryKey = ['hosting-bucket', ...key, scope.project.id, scope.project.production_id,
    item.id, item.bucket_id, item.placement_id, access.mode]
  const [denied, setDenied] = useState<'read' | 'action'>()
  const [closing, setClosing] = useState(false)
  const result = useQuery({
    queryKey: [...queryKey, 'detail'], queryFn: ({ signal }) => readBucket(scope, signal),
    enabled: access.read && !denied, retry: false, gcTime: 0, refetchOnMount: 'always',
  })
  const missing = result.error instanceof BucketError && result.error.reason === 'missing'
  const lost = !!denied || (result.error instanceof BucketError && result.error.reason === 'denied')
  const palette = usePublishDetail({
    ...emptyHosting, active: 'overview', crumbMark: <FolderOpen aria-hidden size={16} />,
  }, lost || missing ? undefined : project)
  const slug = scope.project.slug
  const [base, org, user] = key
  useEffect(() => {
    if (!lost && !missing) return
    const identity = [base, org, user]
    // Only reads need an access refresh here. useProjectChange already
    // refreshes after a denied action.
    if (lost && denied !== 'action') void client.invalidateQueries({ queryKey: ['hosting-capabilities', ...identity] })
    const refetchType = lost ? 'none' : 'active'
    void client.invalidateQueries({ queryKey: ['hosting-production', ...identity, slug], refetchType })
    void client.invalidateQueries({ queryKey: ['hosting-directory', ...identity], refetchType })
  }, [client, base, org, user, lost, denied, missing, slug])
  if (lost || missing || result.isError) {
    return <DetailMessage title={lost ? 'Your access to file storage changed' :
      missing ? 'File storage not found in Production' : 'Couldn’t load file storage'}
      retry={lost || missing ? undefined : result.refetch}>
      <Link className="hd-link" to="/hosting/$project/production" params={{ project: slug }}>Back to project map</Link>
    </DetailMessage>
  }
  if (!result.data || !result.isFetchedAfterMount) return <div className="hosting-page hd-page">
    <p role="status" className="hd-empty">Loading file storage…</p>
  </div>
  // A closing response fences uploads immediately, including across a tab
  // switch while the refreshed detail is still in flight.
  const view: BucketView = {
    ...scope, access, member: !service.caps.production, queryKey, refreshDetail: result.refetch,
    onDenied: setDenied, onClosing: () => setClosing(true),
    bucket: closing ? { ...result.data, state: 'closing' } : result.data,
  }
  return <>
    <BucketPanel key={settings ? 'settings' : 'files'} service={service} view={view} settings={settings} />
    {palette}
  </>
}

function BucketPanel({ service, view, settings }: {
  service: Props['project']['service']; view: BucketView; settings: boolean
}) {
  const input = useRef<HTMLInputElement>(null)
  const change = useBucketChange(() => view.onDenied('action'))
  const { bucket, access, item, project } = view
  const closing = item.state === 'closing' || bucket.state === 'closing'
  const { usage, limits } = bucket
  const full = usage.objects + usage.reserved_objects + usage.pending_removal_objects >= limits.bucket_objects
  const upload = !settings && (access.write || view.member) && <button type="button" className="hosting-control"
    disabled={change.busy || !access.write || closing || full} onClick={() => input.current?.click()}>
    <Upload size={15} aria-hidden />Upload
  </button>
  return (
    <ServiceFrame service={service} mark={<FolderOpen aria-hidden size={24} />}
      status={<StateDot label={closing ? 'Closing' : 'Ready'} positive={!closing} waiting={closing} />}
      address={<span className="hd-address"><Lock size={13} aria-hidden />Private file storage</span>} action={upload}>
      <DetailTabs active={settings ? 'settings' : 'files'}>
        <Link {...bucketTarget(project.slug, item.id)} aria-current={!settings ? 'page' : undefined}
          data-tab-on={!settings ? '' : undefined}>Files</Link>
        <Link {...bucketTarget(project.slug, item.id, 'settings')} aria-current={settings ? 'page' : undefined}
          data-tab-on={settings ? '' : undefined}>Settings</Link>
      </DetailTabs>
      {!service.caps.production ? <ReadOnlyBar /> : !settings && (!access.write || !access.deleteFiles) &&
        <div className="service-bar" role="note"><Lock size={14} aria-hidden />
          {!access.write && !access.deleteFiles ? 'You can list and download files only.' :
            !access.write ? 'You need storage write access to upload files.' : 'You need storage delete access to remove files.'}
        </div>}
      {closing && <div role="status" className="service-bar">This bucket is closing. Uploads are off.
        {access.remove && ' Finish deleting it in Settings after cleanup.'}</div>}
      {!settings && !closing && full &&
        <p role="status" className="service-bar">File limit reached. Remove a file or wait for pending operations to finish.</p>}
      {settings ? <BucketSettings view={view} change={change} closing={closing} /> :
        <BucketFiles view={view} change={change} input={input} canUpload={access.write && !closing && !full} />}
    </ServiceFrame>
  )
}

function BucketSettings({ view, change, closing }: {
  view: BucketView; change: ReturnType<typeof useBucketChange>; closing: boolean
}) {
  const { access, bucket, project, item } = view
  const { usage, limits } = bucket
  const navigate = useNavigate()
  const trigger = useRef<HTMLButtonElement>(null)
  const [review, setReview] = useState<Project>()
  const [confirm, setConfirm] = useState('')
  const blocker = usage.objects ? 'Delete ' + fileCount(usage.objects) + ' in Files first.'
    : usage.reserved_objects || usage.reserved_bytes ? 'Wait for uploads to finish.'
    : usage.pending_removal_objects || usage.pending_removal_bytes ? 'Wait for files to finish deleting.' : ''
  const permitted = access.remove && !blocker
  const stale = !!review && review.revision !== project.revision
  const close = () => { setReview(undefined); setConfirm(''); change.clear() }
  const label = closing ? 'Finish deletion' : 'Delete bucket'
  const check = <button type="button" className="hosting-control" disabled={change.busy}
    onClick={() => change.refresh(project.slug)}><RefreshCw size={13} aria-hidden />Refresh</button>
  function remove() {
    if (!review || stale || !permitted || confirm !== item.name) return
    void change.write(project.slug, async (signal) => {
      const result = await deleteBucket({ project: review, item }, confirm, signal)
      if (signal.aborted) return
      return () => {
        close()
        if (result.state === 'closing') view.onClosing()
        else void navigate({ to: '/hosting/$project/production', params: { project: project.slug }, replace: true })
      }
    })
  }

  return <>
    <ServiceSettings sections={[
      { title: 'Access', rows: [
        { label: 'Private', detail: 'Only people with storage access to this project can read files.',
          field: <span className="inline-flex items-center gap-1.5"><Lock size={13} aria-hidden />Production</span> },
        { label: 'Public links', detail: 'Files can’t be shared with a public link.', soon: true },
        { label: 'Storage limits', detail: bucketSize(limits.file_bytes) + ' per file · ' +
          fileCount(limits.bucket_objects) + ' per bucket. This instance shares ' + bucketSize(limits.instance_bytes) +
          ' and ' + fileCount(limits.instance_objects) + ' across project buckets. Your plan may have a lower limit.' },
      ] },
      { title: 'Connected apps', rows: [
        { label: 'Connect an app', detail: 'Connecting apps is coming soon.', soon: true },
      ] },
      { title: 'Delete ' + item.name, rows: [
        { label: 'Delete bucket', detail: blocker || (closing ?
          'Cleanup is in progress. Retry deletion when it finishes.' : 'Permanently removes this empty bucket from the project.'),
          rule: !access.remove ? 'Requires an owner or admin with permission to delete file storage.' : undefined,
          field: <div className="flex flex-wrap gap-2">
            {(!!blocker || closing) && check}
            <button ref={trigger} className="hosting-control" type="button" disabled={!permitted || change.busy}
              onClick={() => { change.clear(); setConfirm(''); setReview(project) }}>{label}</button>
          </div> },
      ] },
    ]} />
    {review && <ProjectForm title="Delete bucket" description="This permanently removes the empty bucket. You can’t undo this."
      trigger={trigger} busy={change.busy} onClose={close} onSubmit={remove} submit={label} danger
      disabled={!permitted || stale || confirm !== item.name} error={change.error}>
      <label className="grid gap-1.5">
        <span>Type <bdi className="font-mono whitespace-pre-wrap">{item.name}</bdi> to delete this bucket</span>
        <input className="project-field" autoComplete="off" spellCheck={false} value={confirm}
          onChange={(event) => setConfirm(event.target.value)} />
      </label>
      {(stale || !permitted) && <p role="alert">{blocker || 'The project changed. Close and review it again.'}</p>}
    </ProjectForm>}
  </>
}
