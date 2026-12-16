import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, Check, FolderCheck, FolderUp, Loader2, UploadCloud } from 'lucide-react'
import { ui } from '@everstack/ui'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { inventory, uploadSite, type Asset, type UploadResult } from '@/server/site-upload'
import { type Site } from '@/server/sites'
import { publicAddress } from '@/lib/hosting-address'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { replayBlock } from '@/lib/replay-privacy'
import { formatBytes } from '@/utils/trace-formatters'

const { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Switch } = ui

type Props = {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  variant?: 'default' | 'outline'
  size?: 'default' | 'sm'
  className?: string
  site?: Site
  baseDomain?: string
  hostLabelSuffix?: string
}

function BuildFolder({ assets, onPick }: { assets: Asset[]; onPick: (files: File[]) => void }) {
  const folder = assets[0]?.file.webkitRelativePath?.split('/')[0]
  const total = assets.reduce((bytes, asset) => bytes + asset.file.size, 0)
  const Icon = assets.length ? FolderCheck : FolderUp
  return (
    <div className="min-w-0 space-y-2">
      <label className="relative flex min-w-0 cursor-pointer items-center gap-3 rounded-lg border border-dashed border-[var(--es-edge-strong)] px-3 py-3.5 transition-colors hover:bg-[var(--es-hover)] has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-[var(--es-focus)]">
        <Icon aria-hidden className="size-5 shrink-0 text-brand-main-300" />
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="truncate font-medium text-brand-main-50" {...replayBlock}>
            {assets.length ? folder || 'Build folder' : 'Choose build folder'}
          </span>
          <span className="text-xs leading-4 text-brand-main-300">
            {assets.length
              ? `${assets.length} ${assets.length === 1 ? 'file' : 'files'} · ${formatBytes(total)}`
              : <>Use the folder containing <code>index.html</code>.</>}
          </span>
        </span>
        <span className="shrink-0 rounded-md px-2.5 py-1 text-xs font-medium shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]">
          {assets.length ? 'Change' : 'Browse'}
        </span>
        <input
          type="file" multiple {...{ webkitdirectory: '' }} aria-label="Build folder"
          className="absolute inset-0 size-full cursor-pointer opacity-0"
          onChange={(event) => {
            const files = Array.from(event.currentTarget.files ?? [])
            event.currentTarget.value = ''
            if (files.length) onPick(files)
          }}
        />
      </label>
      {!!assets.length && (
        <details className="text-xs text-brand-main-300">
          <summary className="cursor-pointer hover:text-brand-main-50">Review public files</summary>
          <ul {...replayBlock} className="mt-2 max-h-32 space-y-1 overflow-auto font-mono">
            {assets.map(({ file, path }) => (
              <li key={path} className="flex justify-between gap-3">
                <span className="min-w-0 break-all">{path}</span>
                <span className="shrink-0 tabular-nums">{formatBytes(file.size)}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

// Existing self-hosted site links may include a path or use local HTTP.
function siteAddress(value: string) {
  try {
    const url = new URL(value)
    return (url.protocol === 'https:' || url.protocol === 'http:') &&
      !url.username && !url.password && !url.search && !url.hash
  } catch {
    return false
  }
}

export function PublishSiteDialog({
  open: controlledOpen,
  onOpenChange,
  variant = 'default',
  size = 'default',
  className,
  site,
  baseDomain,
  hostLabelSuffix = '',
}: Props) {
  const redesign = useHostingRedesign()
  const [localOpen, setLocalOpen] = useState(false)
  const open = controlledOpen ?? localOpen
  const [assets, setAssets] = useState<Asset[]>([])
  const [name, setName] = useState(site?.slug ?? '')
  const [spa, setSpa] = useState(site?.spaFallback ?? false)
  const [noindex, setNoindex] = useState(site?.access === 'noindex')
  const [error, setError] = useState('')
  const [progress, setProgress] = useState('')
  const [live, setLive] = useState<UploadResult>()
  const task = useRef<AbortController | null>(null)
  const title = useRef<HTMLHeadingElement>(null)
  const cache = useQueryClient()
  const allowed = usePermissions().can('resource:edit')
  useEffect(() => () => task.current?.abort(), [])
  if (!allowed || (site && site.status !== 'active')) return null

  const slug = name.trim().toLowerCase()
  const maxLength = 63 - hostLabelSuffix.length
  const invalid = !!slug && (slug.length > maxLength || !/^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$/.test(slug))
  const addressTail = site?.url?.startsWith('https://' + site.slug)
    ? site.url.slice('https://'.length + site.slug.length).split('/')[0]
    : baseDomain && hostLabelSuffix + '.' + baseDomain
  function show(next: boolean) {
    if (task.current) return
    if (controlledOpen === undefined) setLocalOpen(next)
    onOpenChange?.(next)
    setName(site?.slug ?? '')
    setSpa(site?.spaFallback ?? false)
    setNoindex(site?.access === 'noindex')
    setLive(undefined)
    setError('')
    setAssets([])
  }
  function pick(files: File[]) {
    setError('')
    try {
      setAssets(inventory(files))
    } catch (cause) {
      setAssets([])
      setError(cause instanceof Error ? cause.message : 'Could not read this folder.')
    }
  }
  async function deploy() {
    if (!assets.length || invalid || task.current) return
    const controller = new AbortController()
    task.current = controller
    setProgress('Checking site…')
    setError('')
    try {
      const result = await uploadSite(
        assets,
        { slug, spa, noindex, createOnly: !site },
        setProgress,
        controller.signal,
      )
      setLive(result)
      void cache.invalidateQueries({ queryKey: ['sites'] })
    } catch (e) {
      setError(controller.signal.aborted ? 'Upload canceled.' : e instanceof Error ? e.message : 'Deployment failed.')
    } finally {
      task.current = null
      setProgress('')
    }
  }
  return (
    <>
      {controlledOpen === undefined && (
        <Button variant={variant} size={size} className={className} onClick={() => show(true)}
          title={site ? 'Deploy new version' : undefined}>
          <UploadCloud aria-hidden className="size-4" />
          {site ? <span className="max-xl:sr-only">Deploy new version</span> : 'Publish site'}
        </Button>
      )}
      <Dialog open={open} onOpenChange={show}>
        <DialogContent
          className="max-h-[calc(100dvh-2rem)] min-w-0 overflow-y-auto sm:max-w-[29rem]"
          showCloseButton={!progress}
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            title.current?.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle ref={title} tabIndex={-1} className="outline-none">
              {live ? 'Site published' : site ? 'Deploy a new version' : 'Publish a static site'}
            </DialogTitle>
            <DialogDescription>
              {live ? `Version ${live.version} is live.`
                : site ? 'The address stays the same. Traffic switches after verification.'
                  : 'All files in the selected folder will be public.'}
            </DialogDescription>
          </DialogHeader>
          {live ? (
            <>
              {(redesign ? publicAddress(live.url) : siteAddress(live.url)) && <a {...replayBlock} href={live.url} target="_blank" rel="noopener noreferrer"
                className="flex min-w-0 items-center gap-2 break-all text-sm text-brand-main-50 hover:underline">
                <Check aria-hidden className="size-4 shrink-0 text-success" />
                {live.url}
                <ArrowUpRight aria-hidden className="size-4 shrink-0 text-brand-main-300" />
              </a>}
              <DialogFooter><Button onClick={() => show(false)}>Done</Button></DialogFooter>
            </>
          ) : (
            <form className="grid min-w-0 gap-4" onSubmit={(e) => { e.preventDefault(); void deploy() }}>
              <fieldset disabled={!!progress} className="grid min-w-0 gap-4 text-[13px]">
                <BuildFolder assets={assets} onPick={pick} />
                <label className="grid min-w-0 gap-1.5">
                  <span>Site name {!site && <span className="text-xs text-brand-main-400"> (optional)</span>}</span>
                  <span data-slot="input-group" className="flex min-w-0 items-center pr-3">
                    <Input {...replayBlock} aria-label="Site name" value={name} readOnly={!!site} aria-invalid={invalid}
                      maxLength={maxLength} placeholder="Generate automatically" autoComplete="off" spellCheck={false}
                      className="h-8 min-w-0 flex-1 font-mono text-xs" onChange={(e) => setName(e.target.value.toLowerCase())} />
                    {addressTail && <span className="max-w-[46%] truncate font-mono text-xs text-brand-main-300" {...replayBlock}>{addressTail}</span>}
                  </span>
                  {invalid && <span role="alert" className="text-xs text-danger">Use 2–{maxLength} letters or numbers, with hyphens only between them.</span>}
                </label>
                <div className="divide-y divide-[var(--es-edge)]">
                  <label className="flex cursor-pointer items-center justify-between gap-4 pb-3">
                    <span>Single-page app
                      <span className="mt-0.5 block text-xs text-brand-main-300">Serve <code>index.html</code> for unmatched routes.</span>
                    </span>
                    <Switch aria-label="Single-page app" checked={spa} onCheckedChange={setSpa} />
                  </label>
                  <label className="flex cursor-pointer items-center justify-between gap-4 pt-3">
                    <span>Discourage indexing
                      <span className="mt-0.5 block text-xs text-brand-main-300">Ask search engines to skip this public site.</span>
                    </span>
                    <Switch aria-label="Discourage indexing" checked={noindex} onCheckedChange={setNoindex} />
                  </label>
                </div>
              </fieldset>
              {error && <p {...replayBlock} role="alert" className="text-[13px] text-danger">{error}</p>}
              <DialogFooter className="es-rule-t flex-row flex-wrap items-center justify-end pt-4">
                {progress && (
                  <span role="status" className="mr-auto flex items-center gap-1.5 text-xs text-brand-main-300">
                    <Loader2 aria-hidden className="size-3.5 motion-safe:animate-spin" />{progress}
                  </span>
                )}
                <Button type="button" variant="outline" disabled={progress === 'Verifying deployment…'}
                  onClick={() => task.current ? task.current.abort() : show(false)}>Cancel</Button>
                <Button type="submit" disabled={!!progress || invalid || !assets.length}>
                  {progress ? 'Deploying…' : site ? 'Deploy version' : 'Publish site'}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
