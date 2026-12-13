"use client"

/**
 * Pick a date and time range: two months side by side (Monday first), then
 * 24-hour times for each end, then Apply. Days after today are disabled, and
 * an end time in the future is clamped to now when applied.
 *
 * `presets` optionally adds a column of quick ranges on the left; picking one
 * is the caller's business (it usually applies at once and closes). A preset
 * can be `disabled` with a short `note` saying why ("Beyond 1 day").
 *
 * `minDate` optionally sets the earliest instant that can be picked: days
 * before it are disabled, and a start before it is raised to it on Apply.
 */
import { useMemo, useState } from "react"
import { Check, ChevronLeft, ChevronRight } from "lucide-react"
import { cn } from "../../lib/utils.js"
import { Button } from "./button"
import { useMediaQuery } from "../../hooks/use-media-query.js"

export type DateTimePickerPreset = {
    label: string
    active?: boolean
    /** Shown but not pickable, for example past the data's retention. */
    disabled?: boolean
    /** A few words under the label, such as why the preset is disabled. */
    note?: string
    onSelect: () => void
}

const WEEKDAYS = ["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"]

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate())
const sameDay = (a: Date, b: Date) => startOfDay(a).getTime() === startOfDay(b).getTime()
const addMonths = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth() + n, 1)
const pad = (n: number) => String(n).padStart(2, "0")
const hhmm = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`

/** "09:30" -> minutes after midnight, or null when it is not a time. */
function parseTime(v: string): number | null {
    const m = /^\s*(\d{1,2})(?::?(\d{2}))?\s*$/.exec(v)
    if (!m) return null
    const h = Number(m[1])
    const min = Number(m[2] ?? 0)
    if (h > 23 || min > 59) return null
    return h * 60 + min
}

// Built from parts, so a DST gap at midnight cannot shift the hour.
const at = (day: Date, minutes: number) =>
    new Date(day.getFullYear(), day.getMonth(), day.getDate(), Math.floor(minutes / 60), minutes % 60)

/** The original instant when the user left this end as it was (keeps seconds). */
const keep = (d: Date, original: Date | undefined) =>
    original && sameDay(d, original) && hhmm(d) === hhmm(original) ? original : d

function gmtOffset() {
    const off = -new Date().getTimezoneOffset()
    const sign = off >= 0 ? "+" : "-"
    const h = Math.floor(Math.abs(off) / 60)
    const m = Math.abs(off) % 60
    return `GMT${sign}${h}${m ? `:${pad(m)}` : ""}`
}

function duration(ms: number) {
    const mins = Math.round(ms / 60_000)
    const d = Math.floor(mins / 1440)
    const h = Math.floor((mins % 1440) / 60)
    const m = mins % 60
    return [d && `${d} ${d === 1 ? "day" : "days"}`, h && `${h} h`, m && `${m} m`].filter(Boolean).join(" ") || "0 m"
}

const monthTitle = (d: Date) => d.toLocaleDateString(undefined, { month: "long", year: "numeric" })
const shortDate = (d: Date) => d.toLocaleDateString(undefined, { month: "short", day: "numeric" })

function Month({
    month,
    start,
    end,
    hover,
    today,
    minDay,
    onPick,
    onHover,
    onPrev,
    onNext,
}: {
    month: Date
    start: Date | null
    end: Date | null
    hover: Date | null
    today: Date
    minDay: Date | null
    onPick: (d: Date) => void
    onHover: (d: Date | null) => void
    onPrev?: () => void
    onNext?: () => void
}) {
    const lead = (month.getDay() + 6) % 7
    const days = new Date(month.getFullYear(), month.getMonth() + 1, 0).getDate()
    // While choosing the end, preview the span up to the hovered day.
    const lo = start
    const hi = end ?? (start && hover && hover > start ? hover : null)

    return (
        <div className="w-[252px] max-w-full">
            <div className="mb-2 flex h-7 items-center justify-between">
                <button
                    type="button"
                    aria-label="Previous month"
                    onClick={onPrev}
                    className={cn(
                        "grid size-7 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50",
                        !onPrev && "invisible",
                    )}
                >
                    <ChevronLeft className="size-4" />
                </button>
                <span className="text-sm font-medium text-brand-main-50">{monthTitle(month)}</span>
                <button
                    type="button"
                    aria-label="Next month"
                    onClick={onNext}
                    disabled={!onNext}
                    className={cn(
                        "grid size-7 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50 disabled:opacity-30 disabled:hover:bg-transparent",
                        onNext === undefined && "invisible",
                    )}
                >
                    <ChevronRight className="size-4" />
                </button>
            </div>
            <div className="grid grid-cols-7" role="group" aria-label={monthTitle(month)} onMouseLeave={() => onHover(null)}>
                {WEEKDAYS.map((w) => (
                    <span key={w} className="grid h-7 place-items-center text-[11.5px] text-brand-main-450">
                        {w}
                    </span>
                ))}
                {Array.from({ length: lead }, (_, i) => (
                    <span key={`l${i}`} />
                ))}
                {Array.from({ length: days }, (_, i) => {
                    const day = new Date(month.getFullYear(), month.getMonth(), i + 1)
                    const future = day > today || (!!minDay && day < minDay)
                    const isStart = !!lo && sameDay(day, lo)
                    const isEnd = !!hi && sameDay(day, hi)
                    const inside = !!lo && !!hi && day > lo && day < startOfDay(hi)
                    const edge = isStart || isEnd
                    const col = (lead + i) % 7
                    return (
                        <button
                            key={i}
                            type="button"
                            disabled={future}
                            data-slot="date-time-day"
                            data-range-middle={inside || undefined}
                            aria-pressed={edge}
                            aria-label={day.toDateString()}
                            onClick={() => onPick(day)}
                            onMouseEnter={() => onHover(day)}
                            className={cn(
                                "relative grid h-[34px] place-items-center text-[13px] tabular-nums outline-none",
                                future ? "cursor-default text-brand-main-450/50" : "text-brand-main-200",
                                inside && "bg-[color:var(--es-date-range-fill,color-mix(in_oklab,var(--color-brand-secondary-600)_30%,transparent))] text-brand-main-50",
                                inside && col === 0 && "rounded-l-lg",
                                inside && col === 6 && "rounded-r-lg",
                                isStart && hi && !isEnd && "bg-[linear-gradient(90deg,transparent_50%,var(--es-date-range-fill,color-mix(in_srgb,var(--color-brand-secondary-600)_30%,transparent))_50%)]",
                                isEnd && lo && !isStart && "bg-[linear-gradient(90deg,var(--es-date-range-fill,color-mix(in_srgb,var(--color-brand-secondary-600)_30%,transparent))_50%,transparent_50%)]",
                            )}
                        >
                            <span
                                className={cn(
                                    "relative z-[1] m-px grid size-[calc(100%-2px)] place-items-center rounded-lg transition-colors",
                                    edge
                                        ? "bg-[color:var(--es-date-endpoint-bg,var(--color-brand-secondary-600))] font-medium text-[color:var(--es-date-endpoint-fg,var(--color-white))]"
                                        : !future && "hover:bg-[var(--es-hover)] hover:text-brand-main-50",
                                )}
                            >
                                {i + 1}
                            </span>
                            {sameDay(day, today) && (
                                <span
                                    aria-hidden
                                    className={cn(
                                        "absolute bottom-[5px] left-1/2 z-[1] size-[3px] -translate-x-1/2 rounded-full",
                                        edge ? "bg-[color:var(--es-date-endpoint-fg,var(--color-white))]" : "bg-current",
                                    )}
                                />
                            )}
                        </button>
                    )
                })}
            </div>
        </div>
    )
}

function TimeField({
    label,
    day,
    value,
    onChange,
    invalid,
}: {
    label: string
    day: Date | null
    value: string
    onChange: (v: string) => void
    invalid: boolean
}) {
    return (
        <label
            className={cn(
                "inline-flex h-[30px] items-center gap-2 rounded-md bg-[var(--es-control-bg)] px-2.5 text-[13px] tabular-nums shadow-[0_0_0_0.5px_var(--es-edge-strong)] focus-within:shadow-[var(--es-date-time-focus,0_0_0_1px_var(--color-brand-secondary-500),0_0_0_4px_color-mix(in_srgb,var(--color-brand-secondary-500)_14%,transparent))]",
                invalid && "shadow-[0_0_0_1px_var(--color-danger-solid)]",
            )}
        >
            <span className="text-brand-main-400">{day ? shortDate(day) : "No day"}</span>
            <input
                aria-label={`${label} time`}
                value={value}
                onChange={(e) => onChange(e.target.value)}
                inputMode="numeric"
                placeholder="HH:MM"
                className="w-[44px] bg-transparent text-brand-main-50 outline-none placeholder:text-brand-main-450"
            />
        </label>
    )
}

export function DateTimePicker({
    dateRange,
    onDateRangeChange,
    onOpenChange,
    presets,
    minDate,
}: {
    dateRange: { start: Date | undefined; end: Date | undefined } | null
    onDateRangeChange: (range: { start: Date; end: Date }) => void
    onOpenChange: (open: boolean) => void
    presets?: DateTimePickerPreset[]
    /** The earliest pickable instant. */
    minDate?: Date
}) {
    const { width } = useMediaQuery()
    const oneMonth = width !== undefined && width < (presets?.length ? 820 : 640)
    const today = useMemo(() => startOfDay(new Date()), [])
    const minDay = minDate ? startOfDay(minDate) : null
    const [start, setStart] = useState<Date | null>(dateRange?.start ? startOfDay(dateRange.start) : null)
    const [end, setEnd] = useState<Date | null>(dateRange?.end ? startOfDay(dateRange.end) : null)
    const [hover, setHover] = useState<Date | null>(null)
    const [startTime, setStartTime] = useState(dateRange?.start ? hhmm(dateRange.start) : "00:00")
    const [endTime, setEndTime] = useState(dateRange?.end ? hhmm(dateRange.end) : hhmm(new Date()))
    // The right-hand month: the range's end month, or this month.
    const [right, setRight] = useState(() => {
        const anchor = dateRange?.end ?? new Date()
        return new Date(anchor.getFullYear(), anchor.getMonth(), 1)
    })
    const left = addMonths(right, -1)
    const atLatest = right.getFullYear() === today.getFullYear() && right.getMonth() === today.getMonth()

    const pick = (day: Date) => {
        if (!start || end) {
            setStart(day)
            setEnd(null)
            return
        }
        if (day < start) {
            setEnd(start)
            setStart(day)
        } else {
            setEnd(day)
        }
        // Ending today defaults to now rather than an hour that hasn't come.
        if (sameDay(day, today) && day >= start) setEndTime(hhmm(new Date()))
    }

    const sMin = parseTime(startTime)
    const eMin = parseTime(endTime)
    const picked = start && sMin !== null ? at(start, sMin) : null
    const from = picked && minDate && picked < minDate ? minDate : picked
    const rawTo = end && eMin !== null ? at(end, eMin) : start && !end && eMin !== null ? at(start, eMin) : null
    const now = new Date()
    const to = rawTo && rawTo > now ? now : rawTo
    const ordered = !!from && !!to && to.getTime() > from.getTime()
    const valid = ordered && sMin !== null && eMin !== null

    const apply = () => {
        if (!valid || !from || !rawTo) return
        const now = new Date()
        const end = keep(rawTo > now ? now : rawTo, dateRange?.end)
        onDateRangeChange({ start: from === minDate ? from : keep(from, dateRange?.start), end })
        onOpenChange(false)
    }

    const note = !start
        ? "Pick a start day, then an end day"
        : sMin === null || eMin === null
          ? "Times are 24-hour, like 09:30"
          : !ordered
            ? "The end must be after the start"
            : `${duration(to!.getTime() - from!.getTime())}${rawTo && rawTo > now ? " · ends now" : ""}${from !== picked ? " · starts at the earliest available" : ""}`

    return (
        <div className="flex max-h-[min(88dvh,var(--radix-popover-content-available-height,88dvh))] max-w-[calc(100vw-2rem-2px)] flex-col overflow-y-auto sm:flex-row">
            {presets && presets.length > 0 && (
                <div
                    role="group"
                    aria-label="Quick ranges"
                    className="grid shrink-0 grid-cols-2 gap-px border-b border-[var(--es-edge)] p-2 sm:flex sm:w-[184px] sm:flex-col sm:border-r sm:border-b-0"
                >
                    {presets.map((p) => (
                        <button
                            key={p.label}
                            type="button"
                            aria-pressed={!!p.active}
                            disabled={p.disabled}
                            onClick={p.onSelect}
                            className={cn(
                                "flex min-h-8 items-center justify-between gap-1 rounded-md px-2 py-1 text-left text-xs transition-colors sm:gap-2 sm:px-2.5 sm:text-[13.5px]",
                                p.disabled
                                    ? "cursor-default text-brand-main-450"
                                    : p.active
                                      ? "bg-[var(--es-press)] text-brand-main-50"
                                      : "text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50",
                            )}
                        >
                            {p.note ? (
                                <span className="flex min-w-0 flex-col">
                                    <span className="sm:whitespace-nowrap">{p.label}</span>
                                    <span className="text-[11.5px] leading-tight text-brand-main-450">{p.note}</span>
                                </span>
                            ) : (
                                p.label
                            )}
                            {p.active && <Check className="size-3.5" />}
                        </button>
                    ))}
                </div>
            )}
            <div className="flex min-w-0 flex-col">
                <div className="flex justify-center gap-7 px-3 pt-4 pb-1.5 sm:px-5">
                    {!oneMonth && (
                        <Month
                            month={left}
                            start={start}
                            end={end}
                            hover={hover}
                            today={today}
                            minDay={minDay}
                            onPick={pick}
                            onHover={setHover}
                            onPrev={() => setRight(addMonths(right, -1))}
                        />
                    )}
                    <Month
                        month={right}
                        start={start}
                        end={end}
                        hover={hover}
                        today={today}
                        minDay={minDay}
                        onPick={pick}
                        onHover={setHover}
                        onPrev={oneMonth ? () => setRight(addMonths(right, -1)) : undefined}
                        onNext={atLatest ? undefined : () => setRight(addMonths(right, 1))}
                    />
                </div>
                <div className={cn("items-center gap-2.5 px-5 pt-2.5 pb-3.5 text-[12.5px] text-brand-main-400",
                    oneMonth ? "grid grid-cols-[auto_minmax(0,1fr)]" : "flex flex-wrap")}>
                    <span>From</span>
                    <TimeField label="Start" day={start} value={startTime} onChange={setStartTime} invalid={sMin === null} />
                    {!oneMonth && <span aria-hidden className="text-brand-main-450">→</span>}
                    <span>to</span>
                    <TimeField
                        label="End"
                        day={end ?? start}
                        value={endTime}
                        onChange={setEndTime}
                        invalid={eMin === null || (!!from && !!to && !ordered)}
                    />
                </div>
                <div className="flex flex-wrap items-center gap-2 border-t border-[var(--es-edge)] py-2.5 pr-3 pl-5 text-[12.5px] text-brand-main-450">
                    <span className="min-w-0 max-sm:basis-full">
                        Local time, {gmtOffset()} · {note}
                    </span>
                    <span className="flex-1" />
                    <Button type="button" variant="transparent" size="sm" onClick={() => onOpenChange(false)}>
                        Cancel
                    </Button>
                    <Button type="button" size="sm" onClick={apply} disabled={!valid}>
                        Apply
                    </Button>
                </div>
            </div>
        </div>
    )
}

