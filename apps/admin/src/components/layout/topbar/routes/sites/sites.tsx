import { Link, useParams } from '@tanstack/react-router'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { useSite } from '@/hooks/sites/use-sites'

function useDetailSlug(): string {
  const params = useParams({ strict: false }) as { slug?: string }
  return params.slug ?? ''
}

function SiteDetailBreadcrumb() {
  const slug = useDetailSlug()
  const { data: site } = useSite(slug)

  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <Link
        to="/sites"
        className="text-sm font-normal text-brand-main-300 transition-colors hover:text-brand-main-100"
      >
        Sites
      </Link>
      <span className="text-sm text-brand-main-400">/</span>
      <span className="max-w-[280px] truncate text-sm font-normal text-brand-main-50">
        {site?.slug || slug}
      </span>
      {site && <SiteStatusBadge status={site.status} />}
    </div>
  )
}

// The page draws its own row (state views, search, Publish site): see
// routes/sites/index.tsx.
export const SitesActions: ActionGroup[] = [
  {
    title: 'Sites',
  },
]

// The site's Copy URL and Open site sit in the page's own row: see
// routes/sites/$slug.tsx.
export const SitesDetailTopbarActions: ActionGroup[] = [
  { title: <SiteDetailBreadcrumb /> },
]
