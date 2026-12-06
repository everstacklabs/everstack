import { useState } from 'react'
import type { NetworkHours, SandboxNetworkHistory, NetworkBucket } from '@/server/sandbox'

const time = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

function rate(bytes: number | null, seconds: number) {
    if (bytes === null || seconds === 0) return 'No sample'
    const value = bytes / seconds
    const unit = Math.min(3, Math.max(0, Math.floor(Math.log2(value || 1) / 10)))
    return `${(value / 1024 ** unit).toLocaleString(undefined, { maximumFractionDigits: 1 })} ${['B', 'KiB', 'MiB', 'GiB'][unit]}/s`
}

export function NetworkChart({ hours, data, selected, error, onRange, onSelect }: {
    hours: NetworkHours
    data?: SandboxNetworkHistory
    selected?: string
    error: Error | null
    onRange: (hours: NetworkHours) => void
    onSelect: (start?: string) => void
}) {
    const [hover, setHover] = useState<string>()
    const series = data?.series ?? []
    const peak = Math.max(0, ...series.map(p => Math.max(p.rx ?? 0, p.tx ?? 0) / (p.seconds || 1)))
    const focus = series.find(p => p.start === (hover ?? selected))
    const endOf = (p: NetworkBucket) => new Date(Date.parse(p.start) + hours * 60_000).toISOString()
    const label = (p: NetworkBucket) => `${time(p.start)} – ${time(endOf(p))} · ${p.seconds ? `Received ${rate(p.rx, p.seconds)}, sent ${rate(p.tx, p.seconds)}` : 'No sample'}`
    return (
        <section aria-label="Network throughput" className="border-b border-[var(--es-edge)] px-4 py-3">
            <div className="flex flex-wrap items-center gap-3">
                <h2 className="mr-auto text-sm font-medium text-brand-main-100">Network throughput</h2>
                <div aria-label="Time range" role="group" className="flex gap-1">
                    {([1, 6, 24] as const).map(h => <button key={h} type="button" aria-pressed={hours === h} onClick={() => onRange(h)}
                        className="rounded px-2 py-1 text-xs text-brand-main-400 aria-pressed:bg-[var(--es-control-bg)] aria-pressed:text-brand-main-50">{h}h</button>)}
                </div>
            </div>
            <div className="my-2 flex flex-wrap items-center gap-3 text-xs text-brand-main-300">
                <span><span className="mr-1 inline-block size-2 rounded-sm bg-sky-400" />Received</span>
                <span><span className="mr-1 inline-block size-2 rounded-sm bg-violet-400" />Sent</span>
                <span className="ml-auto tabular-nums">{focus ? label(focus) : peak ? `Scale 0 to ${rate(peak, 1)}` : 'Average bytes per second'}</span>
            </div>
            {data ? <>
                <div className="flex h-24 items-end border-y border-[var(--es-edge)]" onMouseLeave={() => setHover(undefined)}>
                    {series.map((p, index) => <button key={p.start} type="button" title={label(p)} aria-label={label(p)} aria-pressed={selected === p.start}
                        tabIndex={p.start === (hover ?? selected ?? series[0]?.start) ? 0 : -1}
                        onKeyDown={e => {
                            const offset = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
                            if (!offset) return
                            e.preventDefault()
                            const next = e.currentTarget.parentElement?.children[index + offset]
                            if (next instanceof HTMLButtonElement) next.focus()
                        }}
                        onMouseEnter={() => setHover(p.start)} onFocus={() => setHover(p.start)} onBlur={() => setHover(undefined)}
                        onClick={() => onSelect(selected === p.start ? undefined : p.start)}
                        className="flex h-full min-w-0 flex-1 items-end hover:bg-[var(--es-control-bg)] aria-pressed:outline aria-pressed:outline-1 aria-pressed:outline-brand-main-300">
                        {p.seconds > 0 && [p.rx, p.tx].map((bytes, i) => <span key={i}
                            className={`min-w-0 flex-1 ${i ? 'bg-violet-400' : 'bg-sky-400'}`}
                            style={{ height: `max(1px, ${100 * (bytes ?? 0) / p.seconds / (peak || 1)}%)` }} />)}
                    </button>)}
                </div>
                <div className="mt-1 flex justify-between text-xs tabular-nums text-brand-main-400">
                    <span>{series.length > 0 && time(series[0].start)}</span>
                    <span>{series.some(p => p.seconds > 0) ? 'Gaps indicate missing samples' : 'No throughput samples in this period'}</span>
                    <span>{time(data.end)}</span>
                </div>
            </> : <p role="status" className="py-5 text-xs text-brand-main-400">{error ? error.message : 'Loading network history…'}</p>}
            <div className="mt-2 text-xs text-brand-main-400">
                {selected ? <button type="button" className="underline" onClick={() => onSelect(undefined)}>Clear interval · {time(selected)}</button>
                    : 'Select an interval to filter the traffic details.'}
            </div>
        </section>
    )
}
