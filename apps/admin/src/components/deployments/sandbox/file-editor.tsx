import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import Editor, { loader, type Monaco } from '@monaco-editor/react'
import type { editor } from 'monaco-editor'
import { useTheme } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import { CONSOLE_META, CONSOLE_SECONDARY } from './console-panel'

// The files panel's editor. Monaco, themed from the panel it sits in so it
// reads as part of the console rather than a dropped-in IDE.

const BY_EXTENSION: Record<string, string> = {
    ts: 'typescript', tsx: 'typescript', mts: 'typescript', cts: 'typescript',
    js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript',
    json: 'json', jsonc: 'json', md: 'markdown', mdx: 'markdown',
    py: 'python', go: 'go', rs: 'rust', rb: 'ruby', php: 'php', java: 'java', kt: 'kotlin',
    c: 'c', h: 'c', cc: 'cpp', cpp: 'cpp', hpp: 'cpp', cs: 'csharp', swift: 'swift',
    sh: 'shell', bash: 'shell', zsh: 'shell', yaml: 'yaml', yml: 'yaml', toml: 'ini', ini: 'ini', conf: 'ini',
    css: 'css', scss: 'scss', less: 'less', html: 'html', htm: 'html', xml: 'xml', svg: 'xml',
    sql: 'sql', graphql: 'graphql', gql: 'graphql', lua: 'lua', r: 'r', dart: 'dart', vue: 'html',
}

const BY_NAME: Record<string, string> = {
    dockerfile: 'dockerfile', makefile: 'makefile', gnumakefile: 'makefile',
    '.bashrc': 'shell', '.bash_profile': 'shell', '.bash_login': 'shell', '.bash_logout': 'shell', '.bash_aliases': 'shell',
    '.profile': 'shell', '.zshrc': 'shell', '.zprofile': 'shell', '.zshenv': 'shell', '.zlogin': 'shell', '.zlogout': 'shell',
    '.kshrc': 'shell', '.envrc': 'shell', bashrc: 'shell', 'bash.bashrc': 'shell', zshrc: 'shell', profile: 'shell',
    bash_completion: 'shell', gemfile: 'ruby', rakefile: 'ruby', vagrantfile: 'ruby', podfile: 'ruby',
    '.env': 'ini', '.gitconfig': 'ini', gitconfig: 'ini', '.editorconfig': 'ini', '.npmrc': 'ini',
    '.gitignore': 'plaintext',
}

// Folders whose files are shell scripts even without an extension.
const SHELL_DIRS = ['/etc/bash_completion.d/', '/etc/profile.d/', '/etc/init.d/', '/usr/share/bash-completion/']

const BY_INTERPRETER: [RegExp, string][] = [
    [/\b(ba|z|k|da|a)?sh\b/, 'shell'], [/\bpython[0-9.]*\b/, 'python'], [/\b(nodejs|node|deno|bun)\b/, 'javascript'],
    [/\bruby\b/, 'ruby'], [/\bperl\b/, 'perl'], [/\bphp\b/, 'php'], [/\blua\b/, 'lua'],
]

// Picks the highlighter from the name first, then the folder, then a
// `#!` line, so extensionless scripts like /etc/bash_completion.d/git-prompt
// are still coloured.
export function languageFor(path: string, content = ''): string {
    const name = path.slice(path.lastIndexOf('/') + 1)
    const lower = name.toLowerCase()
    if (BY_NAME[lower]) return BY_NAME[lower]
    if (lower.startsWith('dockerfile')) return 'dockerfile'
    if (lower.startsWith('.env')) return 'ini'
    const dot = lower.lastIndexOf('.')
    const byExt = dot > 0 ? BY_EXTENSION[lower.slice(dot + 1)] : undefined
    if (byExt) return byExt
    if (SHELL_DIRS.some((dir) => path.startsWith(dir))) return 'shell'
    const head = content.replace(/^\uFEFF/, '')
    if (head.startsWith('#!')) {
        const line = head.split('\n', 1)[0]
        for (const [pattern, language] of BY_INTERPRETER) if (pattern.test(line)) return language
    }
    return 'plaintext'
}

// Monaco loads from a CDN on first use. Starting that when the files panel
// opens means it is usually ready before a file is clicked.
export function preloadFileEditor() {
    void loader.init().catch(() => undefined)
}

const EDITOR_FONT = '"Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace'

// Shown until Monaco is ready, with the editor's own metrics, so opening a
// file never flashes an empty panel.
function StaticView({ value, background }: { value: string; background?: string }) {
    const lines = value.split('\n')
    return (
        <div aria-hidden className="absolute inset-0 overflow-hidden pt-1" style={{ background, fontFamily: EDITOR_FONT, fontSize: 12, lineHeight: '20px' }}>
            {lines.slice(0, 200).map((line, i) => (
                <div key={i} className="flex whitespace-pre">
                    <span className={cn('w-[42px] shrink-0 pr-[18px] text-right', CONSOLE_META)}>{i + 1}</span>
                    <span className={cn('pl-[10px]', CONSOLE_SECONDARY)}>{line}</span>
                </div>
            ))}
        </div>
    )
}

// The first ancestor with a painted background: the panel's surface.
function surfaceColor(el: HTMLElement | null): string | undefined {
    for (let node = el; node; node = node.parentElement) {
        const bg = getComputedStyle(node).backgroundColor
        const m = bg.match(/rgba?\(([^)]+)\)/)
        if (!m) continue
        const [r, g, b, a = '1'] = m[1].split(/[ ,/]+/).filter(Boolean)
        if (Number(a) === 0) continue
        return '#' + [r, g, b].map((v) => Math.round(Number(v)).toString(16).padStart(2, '0')).join('')
    }
    return undefined
}

export function FileEditor({ sandboxId, path, value, onChange, onSave }: {
    sandboxId: string
    path: string
    value: string
    onChange: (value: string) => void
    onSave: () => void
}) {
    const { resolvedTheme } = useTheme()
    const light = resolvedTheme === 'light'
    const lightRef = useRef(light)
    lightRef.current = light
    const hostRef = useRef<HTMLDivElement>(null)
    const monacoRef = useRef<Monaco | null>(null)
    // The plain copy of the file stays over the editor until Monaco has
    // painted, so opening a file never shows an empty panel.
    const [painted, setPainted] = useState(false)
    const [surface, setSurface] = useState<string>()
    const [unavailable, setUnavailable] = useState(false)
    useLayoutEffect(() => setSurface(surfaceColor(hostRef.current)), [light])
    // Monaco comes from a CDN; an install that can't reach it gets a plain
    // text box instead of a copy that looks loaded but can't be edited.
    useEffect(() => {
        let live = true
        loader.init().catch(() => { if (live) setUnavailable(true) })
        return () => { live = false }
    }, [])
    // The command is registered once; keep it calling the latest save.
    const saveRef = useRef(onSave)
    saveRef.current = onSave

    // Reads the theme through a ref: Editor keeps the first beforeMount it
    // is given, so a closure would miss a toggle made while Monaco loads.
    const applyTheme = (monaco: Monaco) => {
        const light = lightRef.current
        const bg = surfaceColor(hostRef.current) ?? (light ? '#ffffff' : '#111318')
        monaco.editor.defineTheme('es-files', {
            base: light ? 'vs' : 'vs-dark',
            inherit: true,
            rules: [],
            colors: {
                'editor.background': bg,
                'editor.lineHighlightBackground': light ? '#00000008' : '#ffffff08',
                'editor.lineHighlightBorder': '#00000000',
                'editorLineNumber.foreground': light ? '#9aa0a6' : '#4b5060',
                'editorLineNumber.activeForeground': light ? '#3c4043' : '#a6acbd',
                'editorGutter.background': bg,
                'scrollbarSlider.background': light ? '#00000018' : '#ffffff14',
                'scrollbarSlider.hoverBackground': light ? '#00000028' : '#ffffff24',
            },
        })
        monaco.editor.setTheme('es-files')
    }

    useEffect(() => {
        if (monacoRef.current) applyTheme(monacoRef.current)
    }, [light]) // eslint-disable-line react-hooks/exhaustive-deps

    // Imports can't resolve outside the sandbox, so type errors would be
    // noise. Syntax errors still show. Restored for the app's other editors.
    useEffect(() => () => {
        const ts = monacoRef.current?.languages.typescript
        ts?.typescriptDefaults.setDiagnosticsOptions({ noSemanticValidation: false, noSyntaxValidation: false })
        ts?.javascriptDefaults.setDiagnosticsOptions({ noSemanticValidation: false, noSyntaxValidation: false })
    }, [])

    const beforeMount = (monaco: Monaco) => {
        monacoRef.current = monaco
        // Defined before the editor exists so its first paint already uses
        // the panel's surface, not Monaco's default white.
        applyTheme(monaco)
        const ts = monaco.languages.typescript
        ts.typescriptDefaults.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false })
        ts.javascriptDefaults.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false })
        ts.typescriptDefaults.setCompilerOptions({ ...ts.typescriptDefaults.getCompilerOptions(), jsx: ts.JsxEmit.Preserve, allowJs: true })
    }

    const onMount = (instance: editor.IStandaloneCodeEditor, monaco: Monaco) => {
        instance.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => saveRef.current())
        instance.focus()
        // Measured before Geist Mono loaded, the cursor drifts off the text.
        void document.fonts?.ready.then(() => monaco.editor.remeasureFonts())
        // Monaco sizes itself on the next frame and draws on the one after.
        requestAnimationFrame(() => requestAnimationFrame(() => setPainted(true)))
    }

    if (unavailable) {
        return (
            <textarea
                aria-label="File contents"
                spellCheck={false}
                className={cn('min-h-0 flex-1 resize-none bg-transparent px-4 pt-1 outline-none', CONSOLE_SECONDARY)}
                style={{ fontFamily: EDITOR_FONT, fontSize: 12, lineHeight: '20px' }}
                value={value}
                onChange={(e) => onChange(e.target.value)}
            />
        )
    }

    return (
        <div ref={hostRef} className="relative min-h-0 flex-1">
            <Editor
                // One model per sandbox file; the extension in the URI lets
                // Monaco parse .tsx and .jsx as JSX.
                path={`sandbox://${sandboxId}${path}`}
                language={languageFor(path, value)}
                theme="es-files"
                value={value}
                onChange={(next) => onChange(next ?? '')}
                beforeMount={beforeMount}
                onMount={onMount}
                loading={null}
                options={{
                    minimap: { enabled: false },
                    fontSize: 12,
                    lineHeight: 20,
                    // Monaco measures glyphs on a canvas, which can't resolve CSS variables;
                    // this is the console's --font-mono spelled out.
                    fontFamily: EDITOR_FONT,
                    lineNumbersMinChars: 3,
                    glyphMargin: false,
                    folding: true,
                    scrollBeyondLastLine: false,
                    renderLineHighlight: 'line',
                    overviewRulerLanes: 0,
                    hideCursorInOverviewRuler: true,
                    padding: { top: 4, bottom: 16 },
                    automaticLayout: true,
                    tabSize: 2,
                    detectIndentation: true,
                    scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8, useShadows: false },
                    stickyScroll: { enabled: false },
                }}
            />
            {!painted && <StaticView value={value} background={surface} />}
        </div>
    )
}
