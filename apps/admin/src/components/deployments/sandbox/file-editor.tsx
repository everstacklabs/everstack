import { useEffect, useRef } from 'react'
import Editor, { type Monaco } from '@monaco-editor/react'
import type { editor } from 'monaco-editor'
import { useTheme } from '@everstack/ui/components'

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
    dockerfile: 'dockerfile', makefile: 'makefile', '.bashrc': 'shell', '.profile': 'shell', '.zshrc': 'shell',
    '.env': 'ini', '.gitignore': 'plaintext',
}

export function languageFor(name: string): string {
    const lower = name.toLowerCase()
    if (BY_NAME[lower]) return BY_NAME[lower]
    if (lower.startsWith('dockerfile')) return 'dockerfile'
    if (lower.startsWith('.env')) return 'ini'
    const dot = lower.lastIndexOf('.')
    return dot > 0 ? BY_EXTENSION[lower.slice(dot + 1)] ?? 'plaintext' : 'plaintext'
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
    const hostRef = useRef<HTMLDivElement>(null)
    const monacoRef = useRef<Monaco | null>(null)
    // The command is registered once; keep it calling the latest save.
    const saveRef = useRef(onSave)
    saveRef.current = onSave

    const applyTheme = (monaco: Monaco) => {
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
        const ts = monaco.languages.typescript
        ts.typescriptDefaults.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false })
        ts.javascriptDefaults.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false })
        ts.typescriptDefaults.setCompilerOptions({ ...ts.typescriptDefaults.getCompilerOptions(), jsx: ts.JsxEmit.Preserve, allowJs: true })
    }

    const onMount = (instance: editor.IStandaloneCodeEditor, monaco: Monaco) => {
        applyTheme(monaco)
        instance.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => saveRef.current())
        instance.focus()
        // Measured before Geist Mono loaded, the cursor drifts off the text.
        void document.fonts?.ready.then(() => monaco.editor.remeasureFonts())
    }

    return (
        <div ref={hostRef} className="min-h-0 flex-1">
            <Editor
                // One model per sandbox file; the extension in the URI lets
                // Monaco parse .tsx and .jsx as JSX.
                path={`sandbox://${sandboxId}${path}`}
                language={languageFor(path.slice(path.lastIndexOf('/') + 1))}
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
                    fontFamily: '"Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace',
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
        </div>
    )
}
