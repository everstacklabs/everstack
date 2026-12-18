import { describe, expect, it } from 'vitest'
import {
    buildLogRows,
    describeEvent,
    filterRows,
    formatDuration,
    parseExit,
    parseLogLines,
    splitPrompt,
    historyToLogRows,
    type HistoryRow,
} from './log-rows'

const rows = (lines: string[]) => buildLogRows(parseLogLines(lines))

describe('parseLogLines', () => {
    it('reads timestamp, stream and text, including trimmed nanoseconds', () => {
        const [e] = parseLogLines([
            '2026-12-05T13:51:26.36430749Z [shell] sandbox:/workspace$',
        ])
        expect(e.rawTime).toBe('2026-12-05T13:51:26.36430749Z')
        expect(e.time?.toISOString()).toBe('2026-12-05T13:51:26.364Z')
        expect(e.stream).toBe('shell')
        expect(e.text).toBe('sandbox:/workspace$')
    })

    it('folds un-prefixed lines into the entry before them', () => {
        const entries = parseLogLines([
            '2026-12-05T13:49:58.315971667Z [shell] ',
            'sandbox:/workspace$',
            '2026-12-05T13:49:58.370471597Z [shell] sandbox:/workspace$',
        ])
        expect(entries).toHaveLength(2)
        expect(entries[0].text).toBe('\nsandbox:/workspace$')
        expect(entries[1].seq).toBe(2)
    })
})

describe('buildLogRows', () => {
    it('groups a shell command with its output and drops bare prompts', () => {
        const r = rows([
            '2026-12-05T13:51:14.352094764Z [system] shell session opened',
            '2026-12-05T13:51:25.710158776Z [shell] sandbox:/workspace$ ls',
            '2026-12-05T13:51:25.722638221Z [shell] a.txt  b.txt',
            '2026-12-05T13:51:26.000000000Z [shell] sandbox:/workspace$',
            '2026-12-05T13:51:27.657829272Z [shell] sandbox:/workspace$ mkdir -p /workspace/preview-qa',
        ])
        expect(r.map((x) => [x.kind, x.title])).toEqual([
            ['event', 'Shell session opened'],
            ['command', 'ls'],
            ['command', 'mkdir -p /workspace/preview-qa'],
        ])
        expect(r[1].output).toEqual([{ stream: 'shell', text: 'a.txt  b.txt' }])
        expect(r[1].cwd).toBe('/workspace')
        expect(r[1].id).toBe(1)
    })

    it('builds an exec block with exit code and duration', () => {
        const r = rows([
            '2026-12-05T13:52:03.118Z [system] $ npm test',
            '2026-12-05T13:52:05.428Z [stdout] > preview-qa@1.0.0 test',
            "2026-12-05T13:52:05.428Z [stderr] Error: Cannot find module 'vitest'",
            '2026-12-05T13:52:05.428Z [exit] exit_code=1 duration_ms=2310',
            '2026-12-05T13:52:06.000Z [system] sandbox created (backend=firecracker, vcpus=1, memory_mb=512)',
        ])
        expect(r).toHaveLength(2)
        expect(r[0]).toMatchObject({
            kind: 'command',
            source: 'api',
            title: 'npm test',
            failed: true,
        })
        expect(r[0].exit).toEqual({
            code: 1,
            durationMs: 2310,
            timedOut: false,
        })
        expect(r[0].output.map((o) => o.stream)).toEqual(['stdout', 'stderr'])
        expect(r[1]).toMatchObject({
            kind: 'event',
            title: 'Sandbox created',
            meta: 'firecracker · 1 vCPU · 512 MB',
        })
    })

    it('lets the exit code decide over stderr', () => {
        const r = rows([
            '2026-12-05T13:52:03.118Z [system] $ git clone https://example.com/repo.git',
            "2026-12-05T13:52:03.118Z [stderr] Cloning into 'repo'...",
            '2026-12-05T13:52:03.118Z [exit] exit_code=0 duration_ms=812',
            '2026-12-05T13:52:04.000Z [system] $ make',
            '2026-12-05T13:52:04.000Z [stderr] make: *** No targets.  Stop.',
        ])
        expect(r[0].failed).toBe(false)
        // An older gateway sends no exit entry: stderr is all there is to go on.
        expect(r[1].failed).toBe(true)
    })

    it('builds 10k lines quickly', () => {
        const lines = ['2026-12-05T13:52:03.118Z [system] $ seq 10000']
        for (let i = 0; i < 10_000; i++)
            lines.push(`2026-12-05T13:52:03.118Z [stdout] ${i}`)
        lines.push('2026-12-05T13:52:03.118Z [exit] exit_code=0 duration_ms=40')
        for (let i = 0; i < 2_000; i++)
            lines.push(
                `2026-12-05T13:52:04.000Z [shell] sandbox:/workspace$ echo ${i}`,
                `2026-12-05T13:52:04.000Z [shell] ${i}`,
            )
        const t0 = performance.now()
        const r = rows(lines)
        const ms = performance.now() - t0
        expect(r).toHaveLength(2_001)
        expect(r[0].output).toHaveLength(10_000)
        expect(ms).toBeLessThan(250)
    })

    it('treats a clean exec as not failed and tolerates older streams without exit entries', () => {
        const r = rows([
            '2026-12-05T13:52:03.118Z [system] $ echo hi',
            '2026-12-05T13:52:03.130Z [stdout] hi',
            '2026-12-05T13:52:03.200Z [system] $ true',
        ])
        expect(r[0]).toMatchObject({ failed: false, exit: null })
        expect(r[0].output).toEqual([{ stream: 'stdout', text: 'hi' }])
        expect(r[1].output).toEqual([])
    })

    it('renders the old per-frame shell stream as plain rows', () => {
        const r = rows([
            '2026-12-05T13:49:58.393779513Z [shell] rkspace$',
            '2026-12-05T13:50:42.785595758Z [shell] [exited]',
        ])
        expect(r.map((x) => [x.kind, x.title])).toEqual([
            ['output', 'rkspace$'],
            ['output', '[exited]'],
        ])
    })

    it('marks failure events', () => {
        const r = rows([
            '2026-12-05T13:50:00Z [system] shell session ended (exit 130)',
            '2026-12-05T13:50:01Z [system] shell read: connection reset',
            '2026-12-05T13:50:02Z [system] shell session ended (exit 0)',
        ])
        expect(r.map((x) => x.failed)).toEqual([true, false, false])
        expect(r[0].meta).toBe('exit 130')
    })
})

describe('helpers', () => {
    it('splitPrompt handles common prompt shapes', () => {
        expect(splitPrompt('sandbox:/workspace$ ls -la')).toEqual({
            cwd: '/workspace',
            command: 'ls -la',
        })
        expect(splitPrompt('root@box:~# whoami')).toEqual({
            cwd: '~',
            command: 'whoami',
        })
        expect(splitPrompt('sandbox:/workspace$')).toEqual({
            cwd: '/workspace',
            command: '',
        })
        expect(splitPrompt('a.txt  b.txt')).toBeNull()
        for (const notPrompt of [
            'README.md:# Title',
            '12:# TODO: fix this',
            'main.py:# comment',
            'price:$ 5',
            '42:#',
        ]) {
            expect(splitPrompt(notPrompt)).toBeNull()
        }
        expect(splitPrompt('dev@host:~/src/app$ make')).toEqual({
            cwd: '~/src/app',
            command: 'make',
        })
        expect(
            splitPrompt(
                'Serving HTTP on 0.0.0.0 port 5173 (http://0.0.0.0:5173/) ...',
            ),
        ).toBeNull()
    })

    it('parseExit reads key=value fields', () => {
        expect(
            parseExit('exit_code=-1 duration_ms=30000 timed_out=true'),
        ).toEqual({
            code: -1,
            durationMs: 30000,
            timedOut: true,
        })
        expect(parseExit('garbage')).toBeNull()
    })

    it('describeEvent capitalises and keeps unknown keys readable', () => {
        expect(describeEvent('shell session opened')).toEqual({
            title: 'Shell session opened',
            meta: null,
        })
        expect(describeEvent('restored (snapshot_id=abc)')).toEqual({
            title: 'Restored',
            meta: 'snapshot id abc',
        })
    })

    it('formatDuration', () => {
        expect(formatDuration(12)).toBe('12 ms')
        expect(formatDuration(2310)).toBe('2.31 s')
        expect(formatDuration(64_000)).toBe('1m 4s')
    })

    it('filterRows by kind, errors and text in output', () => {
        const r = rows([
            '2026-12-05T13:52:03.118Z [system] $ npm test',
            "2026-12-05T13:52:05.428Z [stderr] Error: Cannot find module 'vitest'",
            '2026-12-05T13:52:05.428Z [exit] exit_code=1 duration_ms=2310',
            '2026-12-05T13:52:06Z [system] shell session opened',
        ])
        expect(filterRows(r, 'errors', '').map((x) => x.title)).toEqual([
            'npm test',
        ])
        expect(filterRows(r, 'system', '').map((x) => x.title)).toEqual([
            'Shell session opened',
        ])
        expect(filterRows(r, 'all', 'vitest').map((x) => x.title)).toEqual([
            'npm test',
        ])
    })
})

describe('historyToLogRows', () => {
    const base = { sandbox_id: 'sb', session_id: 's1', level: 'info' }
    const exec = (seq: number, stream: string, line: string, extra: Partial<HistoryRow> = {}): HistoryRow => ({
        ...base, ts: '2026-12-06T10:00:00.123456789Z', block_id: 'b1', seq, stream, source: 'exec', line, command: 'npm test', exit_code: 1, ...extra,
    })
    it('folds an exec block into one command row', () => {
        const rows = historyToLogRows([
            exec(0, 'system', '$ npm test'),
            exec(1, 'stdout', 'running'),
            exec(2, 'stderr', 'FAIL', { level: 'error' }),
            exec(3, 'exit', 'exit_code=1 duration_ms=40', { level: 'error' }),
        ])
        expect(rows).toHaveLength(1)
        expect(rows[0]).toMatchObject({ kind: 'command', source: 'api', title: 'npm test', failed: true, session: 's1' })
        expect(rows[0].output).toEqual([{ stream: 'stdout', text: 'running' }, { stream: 'stderr', text: 'FAIL' }])
        expect(rows[0].exit).toEqual({ code: 1, durationMs: 40, timedOut: false })
    })

    it('titles a block from its command when the head is on an unloaded page', () => {
        const rows = historyToLogRows([exec(2, 'stdout', 'tail line'), exec(3, 'exit', 'exit_code=0 duration_ms=5', { exit_code: 0 })])
        expect(rows[0]).toMatchObject({ title: 'npm test', failed: false })
        expect(rows[0].output).toEqual([{ stream: 'stdout', text: 'tail line' }])
    })

    it('renders lifecycle events as event rows', () => {
        const rows = historyToLogRows([
            { ...base, ts: '2026-12-06T09:00:00Z', block_id: 'e1', seq: 0, stream: 'system', source: 'lifecycle', line: 'sandbox created (backend=firecracker, vcpus=1)' },
            { ...base, ts: '2026-12-06T09:01:00Z', block_id: 'e2', seq: 0, stream: 'system', source: 'lifecycle', level: 'error', line: 'sandbox errored' },
        ])
        expect(rows.map((r) => [r.kind, r.title, r.failed])).toEqual([['event', 'Sandbox created', false], ['event', 'Sandbox errored', true]])
        expect(rows[0].meta).toBe('firecracker · 1 vCPU')
    })

    it('shows app output, groups process and automation output, and shows skipped runs', () => {
        const rows = historyToLogRows([
            exec(0, 'stdout', 'listening on :3000', { block_id: 'app', source: 'app', command: 'release a' }),
            exec(0, 'system', '$ sleep 30', { block_id: 'p', source: 'process', command: 'sleep 30', exit_code: undefined }),
            exec(65536, 'stdout', 'started', { block_id: 'p', source: 'process', command: 'sleep 30', exit_code: undefined }),
            exec(0, 'system', '$ [cron nightly] backup', { block_id: 'run', source: 'automation', command: '[cron nightly] backup' }),
            exec(0, 'system', "Cron 'nightly' skipped: instance is paused", { block_id: 'skip', source: 'automation', command: undefined }),
        ])
        expect(rows.map(({ source, kind }) => [source, kind])).toEqual([
            ['app', 'output'], ['process', 'command'], ['automation', 'command'], ['automation', 'event'],
        ])
        expect(rows[0].title).toBe('listening on :3000')
        expect(rows[1].output).toEqual([{ stream: 'stdout', text: 'started' }])
        expect(rows[1].exit).toBeNull()
        expect(rows[3].title).toContain('skipped: instance is paused')
    })

    it('keeps the same id for a block across calls', () => {
        const first = historyToLogRows([exec(3, 'exit', 'exit_code=1 duration_ms=40')])
        const second = historyToLogRows([exec(0, 'system', '$ npm test'), exec(3, 'exit', 'exit_code=1 duration_ms=40')])
        expect(second[0].id).toBe(first[0].id)
    })
})
