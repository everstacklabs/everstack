import { useId } from 'react'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'

const cells = [0, 1, 2, 3]

function Caption({ name, labelId }: { name?: string; labelId?: string }) {
  return (
    <div className="flex h-[60px] items-center gap-3 px-3.5">
      <SkelBlock className="size-6" />
      <div className="grid min-w-0 flex-1 gap-1.5">
        {name
          ? <span id={labelId} className="truncate text-sm font-medium text-brand-main-50">
              <span className="sr-only">Loading app for </span>{name}
            </span>
          : <SkelLine className="w-2/3" />}
        <SkelLine className="w-1/2" />
      </div>
    </div>
  )
}

export function AppSkeleton({ name }: { name?: string }) {
  const labelId = useId()
  return (
    <div className="hosting-card min-w-0" aria-busy="true" aria-labelledby={name ? labelId : undefined} role={name ? 'status' : undefined}>
      <SkelBlock className="aspect-[1.7] rounded-t-[inherit] rounded-b-none" />
      <Caption name={name} labelId={labelId} />
    </div>
  )
}

export function ResourceSkeleton({ label }: { label?: string }) {
  const labelId = useId()
  return (
    <div className="hosting-card min-h-[66px] content-center" aria-busy="true" aria-labelledby={label ? labelId : undefined} role={label ? 'status' : undefined}>
      {label && <span id={labelId} className="sr-only">{label}</span>}
      <Caption />
    </div>
  )
}

export function HostingSkeleton() {
  return (
    <div role="status" aria-label="Loading hosting overview" className="grid gap-5">
      <div className="grid grid-cols-2 divide-x divide-[var(--es-edge)] rounded-xl shadow-[0_0_0_1px_var(--es-edge)] md:grid-cols-4">
        {cells.map((key) => (
          <div key={key} className="grid gap-3 p-4"><SkelLine className="w-14" /><SkelBlock className="h-4 w-24" /></div>
        ))}
      </div>
      <div className="hosting-map">
        <div className="hosting-grid">{cells.map((key) => <AppSkeleton key={key} />)}</div>
        <div className="hosting-grid">{cells.map((key) => <ResourceSkeleton key={key} />)}</div>
      </div>
    </div>
  )
}
