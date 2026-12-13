// @vitest-environment jsdom
import { useState } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { CodeInput, SyntaxText } from './function-code'
import { CODE_STARTERS, draftProblem, draftToCreate, newDraft, type FunctionDraft } from './function-draft'
import { DraftForm } from './function-editor'
import { runtimeOption } from './function-model'
import { TryFields, TryResult } from './try-it'

let mode = 'dark'
vi.mock('@everstack/ui/components', async (importOriginal) => ({
  ...await importOriginal<typeof import('@everstack/ui/components')>(),
  useTheme: () => ({ resolvedTheme: mode }),
}))

afterEach(() => {
  cleanup()
  mode = 'dark'
})

function form(draft: FunctionDraft, onChange = vi.fn()) {
  return <DraftForm draft={draft} onChange={onChange} creating codeAvailable />
}

const editor = () => screen.getByRole('textbox', { name: 'Code' }) as HTMLTextAreaElement
const mirror = (input = editor()) => input.parentElement!.querySelector<HTMLElement>('[aria-hidden="true"]')
const colors = (element: Element | null) => new Set(Array.from(element?.querySelectorAll<HTMLElement>('span[style]') ?? [], (token) => token.style.color))
async function highlighted(get: () => Element | null) {
  await waitFor(() => expect(colors(get()).size).toBeGreaterThan(1), { timeout: 4000 })
}

it('previews each runtime in its own grammar and only inserts an example on request', async () => {
  const change = vi.fn()
  const draft = { ...newDraft('code'), name: 'hello' }
  const view = render(form(draft, change))
  for (const [alias, language, file] of [
    ['python', 'python', 'function.py'],
    ['node20', 'javascript', 'function.mjs'],
    ['deno', 'typescript', 'function.ts'],
  ]) {
    const runtime = runtimeOption(alias)!
    expect(runtime.language).toBe(language)
    view.rerender(form({ ...draft, runtime: runtime.value }, change))
    expect(screen.getByText(file)).toBeTruthy()
    await highlighted(() => mirror())
    expect(mirror()?.textContent).toBe(CODE_STARTERS[runtime.value])
    expect(editor().value).toBe('')
    expect(change).not.toHaveBeenCalled()
    expect(draftProblem(draft)).toBe('Write the code to run.')
  }
  fireEvent.click(screen.getByRole('button', { name: 'Use example' }))
  const next = change.mock.calls[0][0]
  expect(draftToCreate(next).isolated).toMatchObject({ runtime: 'deno', code: CODE_STARTERS.deno })
  view.rerender(form(next, change))
  expect(screen.queryByText('Use example')).toBeNull()
  expect(document.activeElement).toBe(editor())
})

it('keeps actual source in sync through editing, selection, scrolling, composition and theme changes', async () => {
  function Editor({ language = 'python' }: { language?: string }) {
    const [value, setValue] = useState('async def handler(args):\n    return "hello"')
    return <CodeInput file="function.py" label="Code" value={value} onChange={setValue} language={language} rows={4} />
  }
  const { rerender } = render(<Editor />)
  const input = editor()
  await highlighted(() => mirror())
  const dark = colors(mirror())
  const code = 'async def handler(args):\n\treturn "<img src=x /> 🙂  שתיים"\n\n'
  input.focus()
  fireEvent.change(input, { target: { value: code } })
  expect(mirror()?.textContent).toBe(code)
  expect(mirror()?.querySelector('img')).toBeNull()
  expect(mirror()?.closest('[data-ph-mask]')).toBeTruthy()
  input.setSelectionRange(10, 15)
  fireEvent.scroll(input, { target: { scrollLeft: 17, scrollTop: 32 } })
  expect(mirror()?.style.transform).toBe('translate(-17px, -32px)')
  mode = 'light'
  rerender(<Editor />)
  await highlighted(() => mirror())
  expect(colors(mirror())).not.toEqual(dark)
  expect([input.selectionStart, input.selectionEnd]).toEqual([10, 15])
  expect(mirror()?.textContent).toBe(input.value)
  fireEvent.compositionStart(input)
  expect(mirror()).toBeNull()
  expect(input.className).not.toContain('text-transparent')
  fireEvent.compositionEnd(input)
  expect(mirror()?.textContent).toBe(code)
  rerender(<Editor language="typescript" />)
  await highlighted(() => mirror())
  expect(input.value).toBe(code)
  expect(mirror()?.textContent).toBe(code)
})

it('preserves plain editable text for unknown runtimes and oversized pastes', () => {
  const draft = { ...newDraft('code'), runtime: 'unknown', code: 'return "literal"' }
  const view = render(form(draft))
  expect(mirror()).toBeNull()
  expect(editor().value).toBe(draft.code)
  const big = 'x'.repeat(100_000)
  view.rerender(form({ ...draft, runtime: 'python3', code: big }))
  expect(editor().value).toBe(big)
  expect(mirror()).toBeNull()
})

it('colors the schema and JSON inputs without interfering with labels, validation or disabled state', async () => {
  const draft = { ...newDraft('url'), schemaText: '{"type":"object","properties":{}}' }
  const change = vi.fn()
  const { rerender } = render(form(draft, change))
  const schema = screen.getByLabelText('Inputs as JSON Schema')
  await highlighted(() => mirror(schema as HTMLTextAreaElement))
  fireEvent.change(schema, { target: { value: '{"type":' } })
  expect(change).toHaveBeenCalledWith({ ...draft, schemaText: '{"type":' })
  const fields = [{ name: 'options', type: 'json' as const, required: true, description: 'Options' }]
  const values = { options: '{"limit":2}' }
  rerender(<TryFields fields={fields} values={values} onChange={change} disabled />)
  const input = screen.getByLabelText(/options JSON/) as HTMLTextAreaElement
  await highlighted(() => mirror(input))
  expect(input.disabled).toBe(true)
  expect(mirror(input)?.textContent).toBe(values.options)
})

it('colors valid results and saved source, leaving non-JSON and errors as plain text', async () => {
  const result = { executionId: 'e', success: true, result: '{"ok":true}', error: '', errorType: '', durationMs: 32 }
  const { container, rerender } = render(<TryResult outcome={{ kind: 'ran', result }} />)
  await highlighted(() => container.querySelector('pre'))
  expect(container.querySelector('pre')?.textContent).toBe('{\n  "ok": true\n}')
  rerender(<TryResult outcome={{ kind: 'ran', result: { ...result, result: 'hello' } }} />)
  expect(container.querySelector('pre')?.innerHTML).toBe('hello')
  rerender(<TryResult outcome={{ kind: 'ran', result: { ...result, success: false, error: 'oops' } }} />)
  expect(container.querySelector('pre')?.innerHTML).toBe('oops')
  rerender(<SyntaxText language="javascript" text={CODE_STARTERS.nodejs20} />)
  await highlighted(() => container.querySelector('code'))
  expect(container.querySelector('code')?.textContent).toBe(CODE_STARTERS.nodejs20)
})
