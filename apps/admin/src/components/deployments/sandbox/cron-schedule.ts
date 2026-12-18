// describeCron turns the common 5-field cron shapes into words, e.g.
// "0 2 * * *" → "Daily at 02:00". It returns null for anything it can't say
// plainly; callers then show the raw expression alone. The scheduler parses
// standard 5-field expressions in the gateway's local time, which is UTC.

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

const isInt = (s: string) => /^\d+$/.test(s)
const pad = (n: number) => String(n).padStart(2, '0')

function ordinal(n: number): string {
    const rem100 = n % 100
    if (rem100 >= 11 && rem100 <= 13) return `${n}th`
    return `${n}${['th', 'st', 'nd', 'rd'][n % 10] ?? 'th'}`
}

export function describeCron(expr: string): string | null {
    const parts = expr.trim().split(/\s+/)
    if (parts.length !== 5) return null
    const [min, hour, dom, mon, dow] = parts
    if (mon !== '*') return null

    const step = (field: string) => (/^\*\/(\d+)$/.exec(field)?.[1])
    const everyDay = dom === '*' && dow === '*'

    if (everyDay && hour === '*') {
        if (min === '*') return 'Every minute'
        const m = step(min)
        if (m) return m === '1' ? 'Every minute' : `Every ${m} min`
        if (isInt(min)) return min === '0' ? 'Every hour' : `Hourly at :${pad(Number(min))}`
        return null
    }
    if (everyDay && isInt(min)) {
        const h = step(hour)
        if (h) return min === '0' ? `Every ${h} hours` : `Every ${h} hours at :${pad(Number(min))}`
    }
    if (!isInt(min) || !isInt(hour)) return null
    const at = `${pad(Number(hour))}:${pad(Number(min))}`

    if (everyDay) return `Daily at ${at}`
    if (dom === '*' && isInt(dow) && Number(dow) <= 7) return `${DAYS[Number(dow) % 7]}s at ${at}`
    if (dom === '*' && dow === '1-5') return `Weekdays at ${at}`
    if (isInt(dom) && dow === '*') return `Monthly on the ${ordinal(Number(dom))} at ${at}`
    return null
}
