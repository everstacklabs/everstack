import { lazy, Suspense } from 'react'
import type { DiffEditorProps, EditorProps } from '@monaco-editor/react'

export type { Monaco } from '@monaco-editor/react'

// Keep Monaco off routes that only render snippets or a touch editor.
// The files panel can start the same import while it lists the directory.
export const loadEditor = () => import('./local-monaco')
const Editor = lazy(loadEditor)
const Diff = lazy(async () => ({ default: (await loadEditor()).DiffEditor }))

export default function CodeEditor(props: EditorProps) {
  return <Suspense fallback={props.loading}><Editor {...props} /></Suspense>
}

export function DiffEditor(props: DiffEditorProps) {
  return <Suspense fallback={props.loading}><Diff {...props} /></Suspense>
}
