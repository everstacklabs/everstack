import { SkelBlock, SkelLine } from '@everstack/ui/rows'

const cells = [0, 1, 2, 3]

function Caption() {
  return (
    <div className="flex h-16 items-center gap-3 px-3.5">
      <SkelBlock className="size-6" />
      <div className="grid flex-1 gap-2"><SkelLine className="w-2/3" /><SkelLine className="w-1/2" /></div>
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
      <div className="hosting-map hosting-skeleton">
        <div className="hosting-grid">
          {cells.map((key) => (
            <div key={key} className="hosting-card">
              <SkelBlock className="aspect-[1.7] max-h-64 rounded-t-[inherit] rounded-b-none" />
              <Caption />
            </div>
          ))}
        </div>
        <div className="hosting-grid">
          {cells.map((key) => <div key={key} className="hosting-card"><Caption /></div>)}
        </div>
      </div>
    </div>
  )
}
