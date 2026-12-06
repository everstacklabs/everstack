import { describe, expect, it } from 'vitest'
import { withAutoStopInterval, type SandboxInstance } from './sandbox'

const base = { id: 'sbx_1', status: 'running' } as SandboxInstance

describe('withAutoStopInterval', () => {
  it('restores the zeros protobuf JSON drops from a server instance', () => {
    const out = withAutoStopInterval({ ...base, state: 'running', autoStopConfigured: true })
    expect(out.autoStopInterval).toBe(0)
    expect(out.autoArchiveInterval).toBe(0)
    expect(out.autoDeleteInterval).toBe(0)
  })

  it('keeps values the server sent', () => {
    const out = withAutoStopInterval({ ...base, state: 'running', autoStopInterval: 15, autoArchiveInterval: 10080, autoDeleteInterval: -1 })
    expect([out.autoStopInterval, out.autoArchiveInterval, out.autoDeleteInterval]).toEqual([15, 10080, -1])
  })

  it('leaves intervals unknown on an instance without the public state', () => {
    const out = withAutoStopInterval(base)
    expect(out.autoStopInterval).toBeUndefined()
    expect(out.autoArchiveInterval).toBeUndefined()
    expect(out.autoDeleteInterval).toBeUndefined()
  })
})
