import { describe, expect, it } from 'vitest'
import {
  cliParts,
  cpuChoices,
  createParams,
  defaultSize,
  draftFrom,
  draftKey,
  draftName,
  draftSearch,
  draftTemplate,
  goParts,
  lineText,
  memoryChoices,
  nodeParts,
  pythonParts,
  type SandboxDraft,
  type LinePart,
} from './command-line'

const templates = [
  { id: 'tpl_node', slug: 'node' },
  { id: 'tpl_ubuntu', slug: 'ubuntu' },
]
const sizes = [
  { id: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 20480 },
  { id: 'small', cpu: 1, memoryMb: 1024, diskMb: 20480 },
  { id: 'medium', cpu: 2, memoryMb: 2048, diskMb: 20480 },
]
const anyValues = { sizes: [], maxCpu: 4, maxMemoryMb: 4096 }
const draft: SandboxDraft = { template: 'ubuntu', cpu: 1, memoryMb: 1024, network: 'allow' }

describe('a draft from the address bar', () => {
  it('starts on Ubuntu, small, full outbound access', () => {
    expect(draftFrom({}, templates, anyValues)).toEqual(draft)
    expect(draftFrom({}, templates, { sizes })).toEqual(draft)
  })

  it('keeps values that can be created', () => {
    expect(draftFrom({ template: 'node', cpu: 2, memory: 4096, network: 'deny' }, templates, anyValues)).toEqual({
      template: 'node',
      cpu: 2,
      memoryMb: 4096,
      network: 'deny',
    })
  })

  it('falls back when a value is unknown or over the limit', () => {
    const made = draftFrom({ template: 'cobol', cpu: 64, memory: 123, network: 'whitelist' }, templates, anyValues)
    expect(made).toEqual(draft)
  })

  it('snaps to a fixed size where the gateway only offers those', () => {
    expect(draftFrom({ cpu: 2, memory: 2048 }, templates, { sizes })).toMatchObject({ cpu: 2, memoryMb: 2048 })
    // Not an offered pair: back to the default size.
    expect(draftFrom({ cpu: 2, memory: 512 }, templates, { sizes })).toMatchObject({ cpu: 1, memoryMb: 1024 })
  })

  it('defaults to the largest size up to small, so a plan capped at nano gets nano', () => {
    expect(defaultSize(sizes)?.id).toBe('small')
    expect(defaultSize([sizes[0]])?.id).toBe('nano')
    expect(defaultSize([sizes[2]])?.id).toBe('medium')
  })

  it('offers only what the gateway allows', () => {
    expect(cpuChoices(anyValues)).toEqual([0.5, 1, 2, 4])
    expect(memoryChoices({ sizes: [], maxMemoryMb: 1024 })).toEqual([512, 1024])
    expect(cpuChoices({ sizes: [] })).toContain(8)
  })

  it('round-trips through the address bar', () => {
    const made: SandboxDraft = { template: 'node', cpu: 0.5, memoryMb: 512, network: 'deny' }
    expect(draftFrom(draftSearch(made), templates, anyValues)).toEqual(made)
  })
})

describe('the line', () => {
  it('is the evs command with the flags the CLI takes', () => {
    expect(lineText(cliParts(draft, { fixedSizes: false }))).toBe(
      'evs sandbox create --template ubuntu --cpu 1 --memory-mb 1024 --network-mode allow',
    )
  })

  it('names the machine class where sizes are fixed', () => {
    expect(lineText(cliParts(draft, { fixedSizes: true, machineClass: 'standard' }))).toBe(
      'evs sandbox create --template ubuntu --cpu 1 --memory-mb 1024 --machine-class standard --network-mode allow',
    )
  })

  it('makes the size one piece when CPU and memory change together', () => {
    const fields = (fixedSizes: boolean) => cliParts(draft, { fixedSizes }).flatMap((part) => (part.field ? [part.field] : []))
    expect(fields(true)).toEqual(['template', 'size', 'network'])
    expect(fields(false)).toEqual(['template', 'cpu', 'memory', 'network'])
  })

  it('is the Node call with the SDK field names', () => {
    const text = lineText(nodeParts({ ...draft, network: 'deny' }, { fixedSizes: false, templateId: 'tpl_ubuntu' }))
    expect(text).toContain('client.agents.createSandbox({')
    expect(text).toContain('template_id: "tpl_ubuntu"')
    expect(text).toContain('cpu_limit: 1, memory_mb: 1024')
    expect(text).toContain('network_mode: "deny"')
  })

  it('is the Python call with the SDK field names', () => {
    const text = lineText(pythonParts({ ...draft, network: 'deny' }, { fixedSizes: false, templateId: 'tpl_ubuntu' }))
    expect(text).toContain('from everstack import Everstack')
    expect(text).toContain('client.agents.sandboxes.create(')
    expect(text).toContain('template_id="tpl_ubuntu"')
    expect(text).toContain('cpu_limit=1, memory_mb=1024')
    expect(text).toContain('network_mode="deny"')
  })

  it('is the Go call with the request field names', () => {
    const text = lineText(goParts({ ...draft, network: 'deny' }, { fixedSizes: false, templateId: 'tpl_ubuntu' }))
    expect(text).toContain('everstack.NewClient(os.Getenv("EVERSTACK_API_KEY"))')
    expect(text).toContain('client.Agents.Sandboxes.Create(context.Background(), map[string]any{')
    expect(text).toContain('"template_id": "tpl_ubuntu"')
    expect(text).toContain('"cpu_limit": 1, "memory_mb": 1024')
    expect(text).toContain('"network_mode": "deny"')
  })

  it('offers the same values to change in every language', () => {
    const fields = (parts: LinePart[]) => parts.flatMap((part) => (part.field ? [part.field] : []))
    const opts = { fixedSizes: true, templateId: 'tpl_ubuntu' }
    const cli = fields(cliParts(draft, { fixedSizes: true }))
    expect(fields(nodeParts(draft, opts))).toEqual(cli)
    expect(fields(pythonParts(draft, opts))).toEqual(cli)
    expect(fields(goParts(draft, opts))).toEqual(cli)
  })
})

describe('the request', () => {
  const template = draftTemplate(draft, templates)!

  it('finds the template by slug', () => {
    expect(template.id).toBe('tpl_ubuntu')
    expect(draftTemplate({ ...draft, template: 'cobol' }, templates)).toBeUndefined()
  })

  it('sends the same values the line shows, with the idle stop both ways the gateway reads it, and no tenant', () => {
    const params = createParams(draft, { templateId: template.id })
    // The reconciler stops at the interval; the older reaper only knows the retention. Both say 15 minutes.
    expect(params).toEqual({
      templateId: 'tpl_ubuntu',
      cpuLimit: 1,
      memoryMb: 1024,
      networkMode: 'allow',
      autoStopInterval: 15,
      idleRetentionSeconds: 900,
    })
    expect(params.idleRetentionSeconds).toBe(params.autoStopInterval! * 60)
    expect(params).not.toHaveProperty('tenantId')
    expect(params).not.toHaveProperty('name')
  })

  it('sends the name the draft was given', () => {
    expect(createParams(draft, { templateId: template.id, name: 'calm-fox' }).name).toBe('calm-fox')
  })

  it('names a draft with two short words', () => {
    expect(draftName([])).toMatch(/^[a-z]+-[a-z]+$/)
    expect(draftName([], () => 0)).toBe('bold-bee')
    expect(draftName([], () => 0.999999)).toBe('wise-wren')
  })

  it('never hands out a name that is taken', () => {
    expect(draftName(['bold-bee'], () => 0)).toBe('bold-bee-2')
    expect(draftName([' Bold-Bee ', 'bold-bee-2'], () => 0)).toBe('bold-bee-3')
    const taken = new Set<string>()
    for (let i = 0; i < 400; i++) {
      const name = draftName(taken)
      expect(taken.has(name)).toBe(false)
      taken.add(name)
    }
  })

  it('leaves the retry key out unless the caller has one', () => {
    expect(createParams(draft, { templateId: template.id })).not.toHaveProperty('requestId')
    expect(createParams(draft, { templateId: template.id, requestId: 'a-key' }).requestId).toBe('a-key')
  })

  it('carries the machine class and disk only where sizes are fixed', () => {
    expect(createParams(draft, { templateId: template.id, machineClass: 'standard', diskMb: 20480 })).toMatchObject({
      machineClass: 'standard',
      diskMb: 20480,
    })
  })

  it('files a retry key under every value that is sent', () => {
    const key = draftKey(draft, { templateId: template.id })
    expect(draftKey(draft, { templateId: template.id })).toBe(key)
    expect(draftKey({ ...draft, network: 'deny' }, { templateId: template.id })).not.toBe(key)
    expect(draftKey({ ...draft, cpu: 2 }, { templateId: template.id })).not.toBe(key)
    expect(draftKey(draft, { templateId: 'tpl_node' })).not.toBe(key)
  })
})
