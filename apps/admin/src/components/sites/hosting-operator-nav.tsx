import { Link, useLocation } from '@tanstack/react-router'
import { cn } from '@/lib/utils'

const links = [
  {
    to: '/sites/operations',
    label: 'Hosted sites',
  },
  { to: '/sites/reports', label: 'Abuse reports' },
] as const

// Cross-tenant navigation stays inside the operator console. The customer
// project dashboard at /sites never imports this component, even when the
// signed-in user also happens to be an Everstack operator.
export function HostingOperatorNav() {
  const { pathname } = useLocation()

  return (
    <div className="flex shrink-0 items-center gap-3 border-b border-brand-main-700/60 px-4 py-2.5">
      <div className="flex items-center gap-2 border-r border-brand-main-700/70 pr-3">
        <span className="flex size-6 items-center justify-center rounded border border-amber-500/25 bg-amber-500/10 text-amber-300 light:text-amber-700">
          <span className="size-1.5 rounded-full bg-current" />
        </span>
        <div>
          <p className="text-[10px] font-semibold uppercase tracking-[0.14em] text-white/55 light:text-black/60">
            Everstack operator
          </p>
          <p className="text-[9px] text-white/30 light:text-black/40">
            Cross-tenant hosting
          </p>
        </div>
      </div>
      <nav
        className="flex w-fit items-center gap-1 overflow-x-auto rounded border border-brand-main-600 bg-brand-main-800/50 p-1"
        aria-label="Hosting operator sections"
      >
        {links.map((link) => {
          const active = pathname.startsWith(link.to)
        })}
      </nav>
    </div>
  )
}
