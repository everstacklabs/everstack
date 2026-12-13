import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { usePermissions } from '@/hooks/auth/use-permissions'
import {
  inventory,
  uploadSite,
  type Asset,
  type UploadResult,
} from '@/server/site-upload'
import { type Site } from '@/server/sites'
import { replayBlock } from '@/lib/replay-privacy'

const { Dialog, DialogContent, DialogDescription, DialogTitle, Input } = ui

type Props = {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  variant?: 'default' | 'outline'
  size?: 'default' | 'sm'
  className?: string
  site?: Site
}

export function PublishSiteDialog({
  open: controlledOpen,
  onOpenChange,
  variant = 'default',
  size = 'default',
  className,
  site,
}: Props) {
  const [localOpen, setLocalOpen] = useState(false)
  const open = controlledOpen ?? localOpen
  const [assets, setAssets] = useState<Asset[]>([])
  const [name, setName] = useState('')
  const [spa, setSpa] = useState(false)
  const [noindex, setNoindex] = useState(false)
  const [error, setError] = useState('')
  const [progress, setProgress] = useState('')
  const [live, setLive] = useState<UploadResult>()
  const task = useRef<AbortController | null>(null)
  const cache = useQueryClient()
  const allowed = usePermissions().can('resource:edit')
  if (!allowed || (site && site.status !== 'active')) return null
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
  async function deploy() {
    if (!assets.length || task.current) return
    const controller = new AbortController()
    task.current = controller
    setProgress('Checking site…')
    setError('')
    try {
      const slug = name.trim().toLowerCase()
      const result = await uploadSite(
        assets,
        { slug, spa, noindex, createOnly: !site },
        setProgress,
        controller.signal,
      )
      setLive(result)
      void cache.invalidateQueries({ queryKey: ['sites'] })
    } catch (e) {
      setError(
        controller.signal.aborted
          ? 'Upload canceled.'
          : e instanceof Error
            ? e.message
            : 'Deployment failed.',
      )
    } finally {
      task.current = null
      setProgress('')
    }
  }
  return (
    <>
      {controlledOpen === undefined && (
        <Button
          variant={variant}
          size={size}
          className={className}
          onClick={() => show(true)}
        >
          <Iconify.Icon icon="lucide:upload-cloud" className="size-4" />
          {site ? 'Deploy new version' : 'Publish site'}
        </Button>
      )}
      <Dialog open={open} onOpenChange={show}>
        <DialogContent className="max-h-[90vh] w-[min(520px,calc(100vw-2rem))] overflow-auto">
          <DialogTitle>
            {live
              ? 'Site published'
              : site
                ? 'Deploy a new version'
                : 'Publish a static site'}
          </DialogTitle>
          <DialogDescription>
            {live
              ? 'Version ' + live.version + ' is live.'
              : site
                ? 'Keep the same address. Traffic switches after all files pass verification.'
                : 'Choose the built folder from your computer. All included files will be public.'}
          </DialogDescription>
          {live ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <a
                {...replayBlock}
                href={live.url}
                target="_blank"
                rel="noopener noreferrer"
                className="break-all text-sm text-brand-main-50 underline underline-offset-2 decoration-[var(--es-edge-strong)] hover:decoration-current"
              >
                {live.url} ↗
              </a>
              <Button onClick={() => show(false)}>Done</Button>
            </div>
          ) : (
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault()
                void deploy()
              }}
            >
              <fieldset disabled={!!progress} className="space-y-4 text-sm">
                <label className="relative flex cursor-pointer flex-col items-center gap-2 rounded-lg border border-dashed border-brand-main-500 px-3 py-6 hover:bg-brand-main-800/40 focus-within:ring-2">
                  <Iconify.Icon
                    icon={
                      assets.length ? 'lucide:folder-check' : 'lucide:folder-up'
                    }
                    className="size-6 text-brand-main-300"
                  />
                  <strong>
                    {assets.length
                      ? assets.length +
                        ' files · ' +
                        (
                          assets.reduce((n, a) => n + a.file.size, 0) /
                          1024 ** 2
                        ).toFixed(2) +
                        ' MiB'
                      : 'Choose build folder'}
                  </strong>
                  <span className="text-xs text-brand-main-300">
                    {assets.length
                      ? 'Choose a different folder'
                      : 'Select dist, build, or out with an index.html'}
                  </span>
                  <input
                    type="file"
                    multiple
                    {...{ webkitdirectory: '' }}
                    aria-label="Build folder"
                    className="absolute inset-0 size-full cursor-pointer opacity-0"
                    onChange={(event) => {
                      const files = Array.from(event.currentTarget.files ?? [])
                      event.currentTarget.value = ''
                      setAssets([])
                      setError('')
                      try {
                        setAssets(inventory(files))
                      } catch (e) {
                        setError((e as Error).message)
                      }
                    }}
                  />
                </label>
                {!!assets.length && (
                  <details className="text-xs">
                    <summary className="cursor-pointer">
                      Review public files
                    </summary>
                    <ul
                      {...replayBlock}
                      className="mt-2 max-h-32 overflow-auto font-mono"
                    >
                      {assets.map((a) => (
                        <li key={a.path}>{a.path}</li>
                      ))}
                    </ul>
                  </details>
                )}
                <label className="grid gap-1.5">
                  Site name
                  <Input
                    value={name}
                    readOnly={!!site}
                    placeholder="Generate automatically"
                    pattern="[a-z0-9][a-z0-9\-]{0,61}[a-z0-9]"
                    onChange={(e) => setName(e.target.value.toLowerCase())}
                  />
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={spa}
                    onChange={(e) => setSpa(e.target.checked)}
                  />
                  Use index.html for single-page app routes
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={noindex}
                    onChange={(e) => setNoindex(e.target.checked)}
                  />
                  Ask search engines to skip this site
                </label>
              </fieldset>
              {error && (
                <p role="alert" className="text-sm text-danger">
                  {error}
                </p>
              )}
              <div className="flex items-center justify-end gap-2">
                <span role="status" className="mr-auto text-xs">
                  {progress}
                </span>
                <Button
                  type="button"
                  variant="outline"
                  disabled={progress === 'Verifying deployment…'}
                  onClick={() =>
                    task.current ? task.current.abort() : show(false)
                  }
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={!!progress || !assets.length}>
                  {progress
                    ? 'Deploying…'
                    : site
                      ? 'Deploy version'
                      : 'Publish site'}
                </Button>
              </div>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
