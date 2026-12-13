import type { MatchableBlock, SandboxLogSource } from '@/utils/esql/sandbox-logs'

/**
 * Turns the sandbox log stream into the rows the Logs tab shows.
 *
 * The gateway sends one SSE event per text line of the backend's log
 * buffer, each formatted `<RFC3339Nano> [<stream>] <text>`. An entry whose
 * text has a newline arrives as several events, the later ones without the
 * prefix; those are folded back into the entry before them.
 *
 * Streams:
 *  - `system`: lifecycle ("sandbox created (...)") or the start of an exec
 *    block (`$ <command>`).
 *  - `stdout` / `stderr`: exec output, or Docker/Kubernetes shell output.
 *  - `exit`: closes an exec block, `exit_code=N duration_ms=M [timed_out=true]`.
 *  - `shell`: interactive shell lines. A line that starts with a prompt
 *    (`sandbox:/workspace$ ls`) is a command; the lines after it are its
 *    output.
 *
 * Rows are grouped from those: one row per lifecycle event, one per command
 * with its output folded under it. Older gateways sent a shell entry per PTY
 * frame and no exit entries; those streams still render, as plain rows.
 */

export type LogStream =
    | 'system'
    | 'stdout'
    | 'stderr'
    | 'exit'
    | 'shell'
    | (string & {})

export interface LogEntry {
    /** Position in the stream; stable for the life of the stream. */
    seq: number
    /** The timestamp exactly as sent (nanosecond precision), or '' if absent. */
    rawTime: string
    time: Date | null
    stream: LogStream
    text: string
}

export interface OutputLine {
    stream: LogStream
    text: string
}

export interface ExitInfo {
    code: number
    durationMs: number | null
    timedOut: boolean
}

export type RowKind = 'event' | 'command' | 'output'
export type RowSource = Exclude<SandboxLogSource, 'exec' | 'lifecycle'> | 'system' | 'api'

export interface LogRow {
    /** Seq of the row's first entry: stable while the stream grows. */
    id: string | number
    kind: RowKind
    source: RowSource
    rawTime: string
    time: Date | null
    /** Event title, command text, or the output line. */
    title: string
    /** Short trailing facts for events ("firecracker · 1 vCPU · 512 MB"). */
    meta: string | null
    /** Working directory read from the shell prompt. */
    cwd: string | null
    output: OutputLine[]
    exit: ExitInfo | null
    /**
     * True when the row is a failure: non-zero exit or timeout when the exit
     * is known, otherwise any stderr; or an error event.
     */
    failed: boolean
    /** Session the row ran in, when known (history rows carry it). */
    session?: string | null
}

const ENTRY_RE =
    /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})) \[([a-z_-]+)\] ?([\s\S]*)$/

/** Parses raw stream lines into entries, folding un-prefixed continuation lines. */
export function parseLogLines(lines: readonly string[]): LogEntry[] {
    const entries: LogEntry[] = []
    for (let i = 0; i < lines.length; i++) {
        const line = lines[i]
        const m = ENTRY_RE.exec(line)
        if (m) {
            const t = new Date(m[1])
            entries.push({
                seq: i,
                rawTime: m[1],
                time: Number.isNaN(t.getTime()) ? null : t,
                stream: m[2],
                text: m[3],
            })
            continue
        }
        const prev = entries[entries.length - 1]
        if (prev) {
            prev.text += '\n' + line
        } else {
            entries.push({
                seq: i,
                rawTime: '',
                time: null,
                stream: 'stdout',
                text: line,
            })
        }
    }
    return entries
}

// `user@host:/path$ cmd`, `sandbox:/workspace$ cmd`, `root@box:~# cmd`.
// The path must start with / or ~ so grep-style output (`README.md:# Title`,
// `12:# TODO`) and text like `price:$ 5` are not read as prompts.
const PROMPT_RE = /^[\w.@-]+:((?:~|\/)[^\s$#]*)[$#](?: (.*))?$/

export function splitPrompt(
    text: string,
): { cwd: string; command: string } | null {
    const firstLine = text.split('\n', 1)[0]
    const m = PROMPT_RE.exec(firstLine)
    if (!m) return null
    const rest = text.slice(firstLine.length)
    return { cwd: m[1], command: ((m[2] ?? '') + rest).trim() }
}

export function parseExit(text: string): ExitInfo | null {
    const fields = new Map<string, string>()
    for (const part of text.trim().split(/\s+/)) {
        const eq = part.indexOf('=')
        if (eq > 0) fields.set(part.slice(0, eq), part.slice(eq + 1))
    }
    const code = Number(fields.get('exit_code'))
    if (!fields.has('exit_code') || !Number.isFinite(code)) return null
    const dur = Number(fields.get('duration_ms'))
    return {
        code,
        durationMs:
            fields.has('duration_ms') && Number.isFinite(dur) ? dur : null,
        timedOut: fields.get('timed_out') === 'true',
    }
}

const META_LABELS: Record<string, (v: string) => string> = {
    backend: (v) => v,
    vcpus: (v) => `${v} vCPU`,
    memory_mb: (v) => `${v} MB`,
    exit: (v) => `exit ${v}`,
}

/**
 * "sandbox created (backend=firecracker, vcpus=1, memory_mb=512)" →
 * title "Sandbox created", meta "firecracker · 1 vCPU · 512 MB".
 */
export function describeEvent(text: string): {
    title: string
    meta: string | null
} {
    const m = /^(.*?)\s*\(([^()]*)\)\s*$/.exec(text)
    const base = (m ? m[1] : text).trim()
    const title = base.charAt(0).toUpperCase() + base.slice(1)
    if (!m) return { title, meta: null }
    const parts = m[2]
        .split(',')
        .map((p) => p.trim())
        .filter(Boolean)
        .map((p) => {
            const kv = /^([\w-]+)[=\s](.+)$/.exec(p)
            if (!kv) return p
            const fmt = META_LABELS[kv[1]]
            return fmt ? fmt(kv[2]) : `${kv[1].replace(/_/g, ' ')} ${kv[2]}`
        })
    return { title, meta: parts.join(' · ') || null }
}

const ERROR_EVENT_RE = /\b(fail(ed|ure)?|error|panic|killed|oom)\b/i

function newRow(
    e: LogEntry,
    kind: RowKind,
    source: RowSource,
    title: string,
): LogRow {
    return {
        id: e.seq,
        kind,
        source,
        rawTime: e.rawTime,
        time: e.time,
        title,
        meta: null,
        cwd: null,
        output: [],
        exit: null,
        failed: false,
    }
}

/** Groups entries into rows. */
export function buildLogRows(entries: readonly LogEntry[]): LogRow[] {
    const rows: LogRow[] = []
    // The exec block being filled (system `$ cmd` until its exit entry).
    let exec: LogRow | null = null
    // The shell command whose output is being collected.
    let shellCmd: LogRow | null = null

    for (const e of entries) {
        if (e.stream === 'exit') {
            const info = parseExit(e.text)
            if (exec && info) {
                exec.exit = info
                // The exit code decides: git, npm and curl write progress to
                // stderr on success.
                exec.failed = info.code !== 0 || info.timedOut
            }
            exec = null
            continue
        }

        if (e.stream === 'system') {
            shellCmd = null
            if (e.text.startsWith('$ ')) {
                exec = newRow(e, 'command', 'api', e.text.slice(2))
                rows.push(exec)
            } else {
                exec = null
                const { title, meta } = describeEvent(e.text)
                const row = newRow(e, 'event', 'system', title)
                row.meta = meta
                row.failed =
                    ERROR_EVENT_RE.test(e.text) ||
                    /\bexit [1-9]\d*\b/.test(meta ?? '')
                rows.push(row)
            }
            continue
        }

        if ((e.stream === 'stdout' || e.stream === 'stderr') && exec) {
            exec.output.push({ stream: e.stream, text: e.text })
            if (e.stream === 'stderr') exec.failed = true
            continue
        }

        // Shell output: the `shell` stream, or stdout/stderr outside an exec
        // block (Docker and Kubernetes tee their shell that way).
        exec = null
        const prompt = splitPrompt(e.text)
        if (prompt) {
            if (!prompt.command) {
                // A bare prompt (Enter on an empty line): nothing ran.
                shellCmd = null
                continue
            }
            shellCmd = newRow(e, 'command', 'shell', prompt.command)
            shellCmd.cwd = prompt.cwd
            rows.push(shellCmd)
            continue
        }
        if (shellCmd) {
            shellCmd.output.push({ stream: e.stream, text: e.text })
            if (e.stream === 'stderr') shellCmd.failed = true
            continue
        }
        const row = newRow(e, 'output', 'shell', e.text)
        row.failed = e.stream === 'stderr'
        rows.push(row)
    }
    return rows
}

/** One stored line from GET /v1/sandbox/{id}/logs/history. */
export interface HistoryRow {
    sandbox_id: string
    session_id: string
    /** RFC 3339 with up to nanosecond precision. */
    ts: string
    block_id: string
    seq: number
    stream: LogStream
    source: SandboxLogSource | (string & {})
    level: 'info' | 'error' | (string & {})
    line: string
    command?: string
    exit_code?: number
}

/**
 * Groups history rows (oldest first, as the page merge keeps them) into the
 * same rows the live tail shows: one per exec block with its output folded
 * in, one per lifecycle event. Rows are grouped by block_id, not by
 * position, so a block split across two pages joins up once both are loaded.
 */
export function historyToLogRows(rows: readonly HistoryRow[]): LogRow[] {
    const out: LogRow[] = []
    const byBlock = new Map<string, LogRow>()
    for (const r of rows) {
        const time = new Date(r.ts)
        const entry: LogEntry = {
            seq: r.seq,
            rawTime: r.ts,
            time: Number.isNaN(time.getTime()) ? null : time,
            stream: r.stream,
            text: r.line,
        }
        const existing = byBlock.get(r.block_id)

        if (r.source === 'exec' || r.source === 'process' || (r.source === 'automation' && r.command)) {
            let row = existing
            if (!row) {
                // The `$ command` head may sit on a page not loaded yet; the
                // command column carries it on every row.
                const source = r.source === 'exec' ? 'api' : r.source === 'process' ? 'process' : 'automation'
                row = newRow(entry, 'command', source, r.command ?? (r.line.startsWith('$ ') ? r.line.slice(2) : r.line))
                row.id = r.block_id
                row.session = r.session_id || null
                byBlock.set(r.block_id, row)
                out.push(row)
            }
            if (r.stream === 'system' && r.line.startsWith('$ ') && r.seq === 0) continue
            if (r.stream === 'exit') {
                const info = parseExit(r.line) ?? (r.exit_code != null ? { code: r.exit_code, durationMs: null, timedOut: false } : null)
                if (info) {
                    row.exit = info
                    row.failed = info.code !== 0 || info.timedOut
                }
                continue
            }
            row.output.push({ stream: r.stream, text: r.line })
            if (r.level === 'error' && !row.exit) row.failed = true
            continue
        }

        if (r.source === 'lifecycle' || r.source === 'automation') {
            if (existing) {
                existing.output.push({ stream: r.stream, text: r.line })
                continue
            }
            const { title, meta } = describeEvent(r.line)
            const row = newRow(entry, 'event', r.source === 'automation' ? 'automation' : 'system', title)
            row.id = r.block_id
            row.meta = meta
            row.session = r.session_id || null
            row.failed = r.level === 'error'
            byBlock.set(r.block_id, row)
            out.push(row)
            continue
        }

        // App journal and shell output are displayed one line at a time.
        const row = newRow(entry, 'output', r.source === 'app' ? 'app' : 'shell', r.line)
        row.id = `${r.block_id}:${r.seq}`
        row.session = r.session_id || null
        row.failed = r.stream === 'stderr' || r.level === 'error'
        out.push(row)
    }
    return out
}

/** What a filter clause can see of a row (see matchesSandboxLogFilter). */
export function matchableRow(row: LogRow, fallbackSession: string | null): MatchableBlock {
    const streams = new Set<string>()
    if (row.kind === 'event') streams.add('system')
    if (row.kind === 'command' && row.source !== 'shell') streams.add('system')
    if (row.source === 'shell' && row.kind !== 'output') streams.add('shell')
    if (row.kind === 'output') streams.add(row.failed ? 'stderr' : 'stdout')
    for (const o of row.output) streams.add(o.stream)
    if (row.exit) streams.add('exit')
    const stderr = row.output.some((o) => o.stream === 'stderr')
    return {
        streams: [...streams],
        source: row.source === 'api' ? 'exec' : row.source === 'system' ? 'lifecycle' : row.source,
        command: row.kind === 'command' ? row.title : null,
        exitCode: row.exit?.code ?? null,
        session: row.session ?? fallbackSession,
        level: row.failed || stderr ? 'error' : 'info',
        lines: [row.title, ...(row.meta ? [row.meta] : []), ...row.output.map((o) => o.text)],
    }
}

export type RowFilter = 'all' | 'commands' | 'errors' | 'system'

export function filterRows(
    rows: readonly LogRow[],
    filter: RowFilter,
    query: string,
): LogRow[] {
    const q = query.trim().toLowerCase()
    return rows.filter((r) => {
        if (filter === 'commands' && r.kind !== 'command') return false
        if (filter === 'errors' && !r.failed) return false
        if (filter === 'system' && r.kind !== 'event') return false
        if (!q) return true
        if (r.title.toLowerCase().includes(q)) return true
        if (r.meta?.toLowerCase().includes(q)) return true
        return r.output.some((o) => o.text.toLowerCase().includes(q))
    })
}

export function formatDuration(ms: number): string {
    if (ms < 1000) return `${ms} ms`
    if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)} s`
    const m = Math.floor(ms / 60_000)
    const s = Math.round((ms % 60_000) / 1000)
    return s ? `${m}m ${s}s` : `${m}m`
}

/** HH:MM:SS.mmm in the viewer's local time. */
export function formatClock(d: Date | null): string {
    if (!d) return '--:--:--.---'
    const p = (n: number, w = 2) => String(n).padStart(w, '0')
    return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
}
