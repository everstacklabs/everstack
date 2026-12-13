import type { AppVariable, AppVariableInput, AppVariablePatch, AppVariables } from '@/server/sandbox-app'

const MAX_VARIABLES = 64
const bytes = (value: string) => new TextEncoder().encode(value).byteLength

/** A missing key is untouched. A null entry stages removal. */
export type VariableEdits = Map<string, AppVariableInput | null>

export type VariableRow = {
  variable: AppVariable | AppVariableInput
  state: 'saved' | 'added' | 'updated' | 'removed'
}

export function variableProblem({ name, value, service_id }: AppVariableInput, original?: AppVariable): string {
  if (service_id !== undefined) return service_id ? '' : 'Select a database.'
  if (!/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(name)) {
    return 'Use up to 128 letters, digits or underscores. Start with a letter or underscore.'
  }
  if (name === 'PORT' || name.startsWith('EVS_')) return 'PORT and names starting with EVS_ are reserved.'
  if (original?.secret && !value) return 'Enter a new value to replace the saved secret.'
  if (value.includes('\0')) return 'Values can’t contain a NUL character.'
  if (bytes(value) > 16 * 1024) return 'A value can use up to 16 KiB.'
  return ''
}

/** Compare against the read model. Saved secrets can only be replaced, never compared. */
export function variablePlan(saved: AppVariables, edits: VariableEdits) {
  const rows: VariableRow[] = []
  const set: AppVariableInput[] = []
  const remove: string[] = []
  const originals = new Set(saved.variables.map((variable) => variable.name))
  for (const original of saved.variables) {
    const edit = edits.get(original.name)
    if (edit === null) {
      rows.push({ variable: original, state: 'removed' })
      remove.push(original.name)
    } else if (edit && !(edit.service_id && edit.service_id === original.service_id) && (original.secret || edit.secret || edit.value !== original.value)) {
      rows.push({ variable: edit, state: 'updated' })
      set.push(edit)
    } else {
      rows.push({ variable: original, state: 'saved' })
    }
  }
  for (const [name, edit] of edits) {
    if (edit && !originals.has(name)) {
      rows.push({ variable: edit, state: 'added' })
      set.push(edit)
    }
  }

  // NAME=value plus a terminator. Only the gateway can count untouched secrets.
  const remaining = rows.filter((row) => row.state !== 'removed')
  const total = remaining.reduce((size, { variable }) => size + bytes(variable.name) + (variable.service_id ? 160 : bytes(variable.value ?? '')) + 2, 0)
  const problem = remaining.length > MAX_VARIABLES
    ? 'An application can have up to 64 variables.'
    : total > 64 * 1024
      ? 'All variable names and values together can use up to 64 KiB.'
      : ''
  const count = set.length + remove.length
  const patch: AppVariablePatch | undefined = count || saved.variables.length || saved.version
    ? { version: saved.version, ...(set.length ? { set } : {}), ...(remove.length ? { remove } : {}) }
    : undefined
  return { rows, patch, count, problem }
}

/**
 * Parse literal KEY=value lines, with optional export, quotes and comments.
 * Never echo a malformed line or expand $ references. A block is staged atomically.
 */
export function parseEnv(text: string, saved?: AppVariables): { entries: AppVariableInput[]; error?: never } | { error: string; entries?: never } {
  const entries: AppVariableInput[] = []
  const names = new Set<string>()
  const lines = text.split(/\r\n?|\n/)
  for (let index = 0; index < lines.length; index++) {
    const line = lines[index].trimStart()
    if (!line || line.startsWith('#')) continue
    const prefix = `Line ${index + 1}. `
    const match = /^(?:export\s+)?([^=\s]+)\s*=\s*(.*)$/.exec(line)
    if (!match) return { error: prefix + 'Expected NAME=value.' }
    const name = match[1]
    let value = match[2]
    const quote = value[0]
    if (quote === '"' || quote === "'") {
      // A quoted value (for example a private key) can span physical lines.
      const parts: string[] = []
      let part = value.slice(1)
      while (true) {
        let end = 0
        while (end < part.length && part[end] !== quote) {
          end += quote === '"' && part[end] === '\\' ? 2 : 1
        }
        parts.push(part.slice(0, end))
        if (end < part.length) {
          if (!/^\s*(?:#.*)?$/.test(part.slice(end + 1))) return { error: prefix + 'Check the quotes around this value.' }
          break
        }
        if (++index === lines.length) return { error: prefix + 'Missing closing quote.' }
        part = lines[index]
      }
      value = parts.join('\n')
      if (quote === '"') value = value.replace(/\\([nr"\\])/g, (_, char) => char === 'n' ? '\n' : char === 'r' ? '\r' : char)
    } else {
      const comment = value.search(/\s#/)
      value = (comment === -1 ? value : value.slice(0, comment)).trimEnd()
    }
    const entry = { name, value, secret: true }
    const problem = variableProblem(entry, saved?.variables.find((item) => item.name === name))
    if (problem) return { error: prefix + problem }
    if (names.has(name)) return { error: prefix + 'This name appears twice.' }
    names.add(name)
    entries.push(entry)
    if (entries.length > MAX_VARIABLES) return { error: 'Paste up to 64 variables at once.' }
  }
  return entries.length ? { entries } : { error: 'Paste at least one NAME=value line.' }
}
