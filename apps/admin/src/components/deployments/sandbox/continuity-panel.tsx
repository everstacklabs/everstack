import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Link } from '@tanstack/react-router'
import type { SandboxInstance } from '@/server/sandbox'
import { continuityFacts } from './continuity'
import { useSandboxBilled } from './use-sandbox-billed'
import { SETTINGS_LINK } from './settings-rows'

/** A sleep archive covers a different set of files from a disk checkpoint. */
export function ContinuityPanel({ instance }: { instance: SandboxInstance }) {
  const redesign = useHostingRedesign()
  const Container = redesign ? 'section' : 'div'
  const info = continuityFacts(instance, useSandboxBilled())
  const rows = [
    ['Sleep preserves', info.scope],
    ['Last verified save', info.save, info.verifiedAt],
    ['Compute', info.billing],
    ['Stop reason', info.reason],
    ['Next action', info.next],
  ]
  return (
    <Container id={redesign ? 'storage' : undefined} aria-label={redesign ? 'Storage and recovery' : undefined}
      className="min-w-0 basis-full border-t border-[var(--es-edge)] pt-3 scroll-mt-4">
      {redesign && <div className="mb-3 flex items-center justify-between gap-2">
        <span className="text-[13px] font-medium text-brand-main-200">Storage and recovery</span>
        <Link to="/deployments/sandboxes" search={{ view: 'volumes' }} className={SETTINGS_LINK}>Instance volumes</Link>
      </div>}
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
        {redesign && ' You can’t detach a volume in the console.'}
      </p>
      {info.alert && <p role="status" className="mt-2 text-[13px] text-warning wrap-anywhere">{info.alert}</p>}
    </Container>
  )
}
