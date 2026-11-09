import { ui } from '@everstack/ui'
import type { RemoteAgent } from '@/hooks/gateway/use-interop'
import { BACKEND_SURFACES, SURFACE_INFO, SURFACES, offeredSurfaces, kindEntry } from './bot-catalog'
import { mutedClass, selectContentClass, selectTriggerClass } from './bot-setup'

const { Checkbox, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

const NONE = '__none__'

/** Checkboxes for the surfaces a kind can use. A surface already on the bot
 *  stays listed so it can be turned off, as long as the gateway allows it. */
export function SurfaceChecklist({
    kind,
    value,
    onChange,
    idPrefix,
}: {
    kind: string
    value: string[]
    onChange: (value: string[]) => void
    idPrefix: string
}) {
    const entry = kindEntry(kind)
    const backend = entry ? BACKEND_SURFACES[entry.id] : []
    const offered = SURFACES.filter((s) => offeredSurfaces(kind).includes(s) || (value.includes(s) && backend.includes(s)))
    const toggle = (surface: string, on: boolean) =>
        onChange(SURFACES.filter((s) => (s === surface ? on : value.includes(s))))
    return (
        <fieldset className="space-y-2">
            <legend className="mb-1 text-sm font-medium">What it may use</legend>
            {offered.map((surface) => {
                const id = `${idPrefix}-surface-${surface}`
                return (
                    <div key={surface} className="flex items-start gap-2">
                        <Checkbox
                            id={id}
                            className="mt-0.5"
                            checked={value.includes(surface)}
                            onCheckedChange={(checked) => toggle(surface, checked === true)}
                        />
                        <Label htmlFor={id} className="flex cursor-pointer flex-col items-start gap-0.5 font-normal">
                            <span className="text-sm">{SURFACE_INFO[surface].label}</span>
                            <span className="text-[11px] leading-4 text-brand-main-300">
                                {SURFACE_INFO[surface].description}
                            </span>
                        </Label>
                    </div>
                )
            })}
            {entry?.hosted && (
                <p className={`text-[11px] ${mutedClass}`}>
                    {entry.name} is hosted by {entry.hosted}, so it can only use tools from this gateway.
                </p>
            )}
            {value.length === 0 && <p className="text-[11px] text-warning">Choose at least one.</p>}
        </fieldset>
    )
}

/** Links a saved A2A remote agent: the address where Everstack agents can
 *  call this bot. */
export function RemoteSelect({
    remotes,
    value,
    onChange,
}: {
    remotes: RemoteAgent[]
    value: string
    onChange: (value: string) => void
}) {
    return (
        <div className="space-y-2">
            <Label htmlFor="bot-remote">Remote agent (optional)</Label>
            <Select
                value={value || NONE}
                onValueChange={(next) => {
                    // Ignore the hidden native select's '' (see external-runs).
                    if (next === NONE) onChange('')
                    else if (remotes.some((r) => r.name === next)) onChange(next)
                }}
            >
                <SelectTrigger id="bot-remote" className={selectTriggerClass}>
                    <SelectValue />
                </SelectTrigger>
                <SelectContent className={selectContentClass}>
                    <SelectItem value={NONE}>None</SelectItem>
                    {remotes.map((r) => (
                        <SelectItem key={r.id} value={r.name}>
                            {r.name}
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
            <p className="text-xs text-brand-main-200">
                The saved A2A connection where Everstack agents can call this bot.
            </p>
        </div>
    )
}
