import type { SandboxInstance } from '@/server/sandbox'
import { continuityFacts } from './continuity'
import { useSandboxBilled } from './use-sandbox-billed'

/** A sleep archive covers a different set of files from a disk checkpoint. */
export function ContinuityPanel({ instance }: { instance: SandboxInstance }) {
  const info = continuityFacts(instance, useSandboxBilled())
  const rows = [
    ['Sleep preserves', info.scope],
    ['Last verified save', info.save, info.verifiedAt],
    ['Compute', info.billing],
    ['Stop reason', info.reason],
    ['Next action', info.next],
  ]
  return (
    <div className="min-w-0 basis-full border-t border-[var(--es-edge)] pt-3">
      <dl aria-label="Recovery and compute" className="grid gap-x-5 gap-y-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,10rem),1fr))]">
        {rows.map(([label, value, exact]) => value && (
          <div key={label} className="min-w-0">
            <dt className="text-xs text-brand-main-400">{label}</dt>
            <dd className="mt-1 text-[13px] text-brand-main-100 tabular-nums wrap-anywhere">
              {value}
              {exact && <span className="mt-0.5 block text-xs text-brand-main-400">{exact}</span>}
            </dd>
          </div>
        ))}
      </dl>
      <p className="mt-3 text-xs leading-5 text-brand-main-400">
        Shell processes end at sleep. Files outside /workspace need separate storage. Mounted volumes have their own retention.
      </p>
      {info.alert && <p role="status" className="mt-2 text-[13px] text-warning wrap-anywhere">{info.alert}</p>}
    </div>
  )
}
