import { useId } from 'react'
import { ChevronLeft, ChevronRight, Lock } from 'lucide-react'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { AddMenu } from './add-menu'
import { BrandMark } from './brand-mark'
import { mainApp } from './map-facts'
import { ResourceLink } from './resource-link'
import type { HostingActions } from './use-hosting-actions'
import { PAGE_SIZE, type useHostingMap } from './use-hosting-map'
import './hosting-page.css'

type Overview = ReturnType<typeof useHostingMap>

export function HostingHeader({ data, actions }: { data: Overview; actions: HostingActions }) {
  const { access, map, instanceName, loading } = data
  const main = mainApp(map.apps)
  const source = main?.release
  const readable = access.sandboxes || access.sites || access.agents || access.storage
  return (
    <header className="hosting-heading">
      <div className="min-w-0 flex-1">
        <h1 className="truncate text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">{instanceName}</h1>
        <div className="mt-px flex min-w-0 items-center gap-1.5 text-xs leading-[17px] text-brand-main-400">
          {source?.repo
            ? <><BrandMark name="github" size={13} /><span className="truncate">{[source.repo, source.ref].filter(Boolean).join(', ')}</span></>
            : 'Hosting overview'}
        </div>
      </div>
      {!loading && readable && !access.create && !access.deploy && !access.publish && (
        <span className="flex items-center gap-1.5 text-xs whitespace-nowrap text-brand-main-400">
          <Lock aria-hidden className="size-3.5" />Read only
        </span>
      )}
      {!loading && !data.accessError && <AddMenu actions={actions} />}
      {main && (
        <ResourceLink resource={{ kind: 'app', id: main.id }} className="hosting-control">
          <span className="truncate">Open {main.name}</span>
        </ResourceLink>
      )}
    </header>
  )
}

type Pages = {
  page: number
  next: boolean
  onPage: (page: number) => void
  label: string
  total?: number
}

export function InventoryPages({ label, page, next, onPage, total }: Pages) {
  const title = useId()
  if (!page && !next) return null
  const pages = total === undefined ? undefined : Math.ceil(total / PAGE_SIZE)
  return (
    <nav aria-labelledby={title} className="mb-3 flex items-center justify-end gap-1 text-xs text-brand-main-300 tabular-nums">
      <span className="mr-auto" id={title}>
        {label}{total !== undefined && ` ${page * PAGE_SIZE + 1} to ${Math.min((page + 1) * PAGE_SIZE, total)} of ${total}`}
      </span>
      <QuietIconButton label="Previous page"
        disabled={!page} icon={<ChevronLeft aria-hidden className="size-4" />} onClick={() => onPage(page - 1)} />
      <span>{page + 1}{pages !== undefined && ` / ${pages}`}</span>
      <QuietIconButton label="Next page"
        disabled={!next} icon={<ChevronRight aria-hidden className="size-4" />} onClick={() => onPage(page + 1)} />
    </nav>
  )
}
