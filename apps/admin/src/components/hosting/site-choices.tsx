import { Link } from '@tanstack/react-router'
import { Globe } from 'lucide-react'
import type { UnplacedSite } from '@/server/hosting-products'
import { bucketSize, fileCount } from './bucket-format'
import { nativeSite } from './hosting-search'
import { siteStatus } from './project-model'
import { StartChoice } from './start-choice'
import type { Start } from './start-registry'

export function siteDetail({ product }: Pick<UnplacedSite, 'product'>) {
  const version = product.current_version ? ' · v' + product.current_version : ''
  return siteStatus(product) + version + ' · ' + fileCount(product.file_count) + ' · ' + bucketSize(product.total_bytes)
}

export function SiteChoices({ sites, next, filtered }: { sites: UnplacedSite[]; next: Start; filtered?: boolean }) {
  if (!sites.length) return <p className="start-note">
    {filtered ? 'No matching websites.' : 'No websites are available outside a project.'}{' '}
    <Link className="underline" to="/sites">Open Sites</Link>
  </p>
  return <>
    <p className="start-note">Websites outside projects</p>
    {sites.map((site) => <StartChoice key={site.id} icon={<Globe size={18} />} title={site.name}
      detail={siteDetail(site)} select={() => next({ kind: 'site', site })} />)}
  </>
}

export function UnplacedSites({ sites, move, start }: { sites: UnplacedSite[]; move: boolean; start?: Start }) {
  if (!sites.length) return null
  return <div className="mt-3.5">
    <h3 className="start-meta mb-1">Websites, {sites.length}</h3>
    {sites.map((site) => <div key={site.id} className="loose-row">
      <Globe aria-hidden size={22} />
      <div className="grid min-w-0 flex-1">
        <Link {...nativeSite(site.product.slug)} className="truncate text-[13px] font-medium text-brand-main-50 hover:underline">
          {site.name}
        </Link>
        <span className="start-meta truncate">{siteDetail(site)}</span>
      </div>
      {start && <div className="loose-actions">
        <button type="button" className="hosting-control" onClick={() => start({ kind: 'site', site })}>Start a project</button>
        {move && <button type="button" className="start-quiet" onClick={() => start({ kind: 'site', site, move })}>
          Move to project
        </button>}
      </div>}
    </div>)}
  </div>
}
