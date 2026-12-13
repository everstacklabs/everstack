import { ui } from '@everstack/ui'
import { useAdkStatus } from '@/hooks/gateway/use-interop'

/** Runtime availability is independent of the run_adk_agent exposure switch. */
export function AdkStatusPanel() {
    const { data, isError } = useAdkStatus()
    if (!data || isError) return null

    return (
        <section className="space-y-1 border-t border-[var(--es-edge)] pt-4">
            <div className="flex items-center gap-2">
                <h2 className="text-sm font-medium text-brand-main-50">Google ADK runtime</h2>
                <ui.Badge variant={data.enabled ? 'success' : 'secondary'}>{data.enabled ? 'Available' : 'Unavailable'}</ui.Badge>
            </div>
            <p className="text-[13px] leading-5 text-brand-main-300">
                {data.enabled ? (
                    <>
                        <code className="text-brand-main-100">run_adk_agent</code> runs Python in an isolated sandbox
                        {data.network_mode && <> with network mode <code className="text-brand-main-100">{data.network_mode}</code></>}.
                        It requires an API key with permissions set to All.
                    </>
                ) : (
                    <>Configure a sandbox backend to make <code className="text-brand-main-100">run_adk_agent</code> available on this instance.</>
                )}
            </p>
        </section>
    )
}
