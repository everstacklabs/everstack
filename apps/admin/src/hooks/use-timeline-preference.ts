import { useEffect, useState } from 'react'

/** Whether a page's timeline is shown: a per-browser preference, off by default. */
export function useTimelinePreference(storageKey: string) {
    const [open, setOpen] = useState(() => {
        try {
            return window.localStorage.getItem(storageKey) === '1'
        } catch {
            return false
        }
    })
    const toggle = () =>
        setOpen((v) => {
            try {
                window.localStorage.setItem(storageKey, v ? '0' : '1')
            } catch {
                // storage unavailable: the choice lasts for this visit
            }
            return !v
        })
    return [open, toggle] as const
}

/** Ticks while live so "now" moves on a quiet stream. */
export function useNow(active: boolean, stepMs = 5000) {
    const [now, setNow] = useState(() => Date.now())
    useEffect(() => {
        if (!active) return
        const id = window.setInterval(() => setNow(Date.now()), stepMs)
        return () => window.clearInterval(id)
    }, [active, stepMs])
    return now
}
