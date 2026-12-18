import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, it } from 'vitest'
import { getProviderAsset, formatProviderName } from './provider-icon'

it('serves local marks for the new hosts and previously unmapped providers', () => {
  for (const [name, label, mono] of [
    ['stepfun', 'StepFun', false],
    ['siliconflow', 'SiliconFlow', false],
    ['upstage', 'Upstage', false],
    ['voyage', 'Voyage AI', false],
    ['chutes', 'Chutes', true],
    ['openai', 'OpenAI', true],
  ] as const) {
    const asset = getProviderAsset(name)
    expect(asset.type).toBe('image')
    expect(formatProviderName(name)).toBe(label)
    expect(Boolean(asset.light)).toBe(mono)
    const file = join(process.cwd(), 'public', asset.value)
    expect(existsSync(file)).toBe(true)
    expect(readFileSync(file, 'utf8')).toContain('<svg')
  }
  expect(getProviderAsset('custom-service').type).toBe('icon')
})
