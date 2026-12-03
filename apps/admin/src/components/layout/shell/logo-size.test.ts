import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('admin shell branding', () => {
  it('uses the compact logo mark in the top bar', () => {
    const source = readFileSync(
      new URL('./console-shell.tsx', import.meta.url),
      'utf8',
    )
    expect(source).toContain('<EverstackLogo size="sm" />')
  })
})
