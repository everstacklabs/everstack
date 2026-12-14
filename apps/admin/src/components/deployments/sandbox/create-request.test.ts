import { describe, expect, it } from 'vitest'
import { resolveSandboxPricing, sandboxMachineProfilesForTier, SANDBOX_MACHINE_PROFILES } from '@/lib/sandbox-pricing'
import type { SandboxCodingAgent, SandboxTemplate } from '@/server/sandbox'
import { lineText } from './command-line'
import {
  addCidr,
  addLabel,
  agentMemoryMb,
  agentMemoryWarning,
  applyTemplate,
  buildCreateRequest,
  chooseNetwork,
  clamp,
  createCliParts,
  createGoParts,
  createNodeParts,
  createParts,
  createPythonParts,
  CUSTOM_IMAGE,
  CUSTOM_SIZE,
  emptyMount,
  FALLBACK_TEMPLATES,
  findCodingAgent,
  getTtlOptionsForTier,
  hourlyEstimate,
  idleStopWords,
  initialForm,
  isLikelyCidr,
  keptWhitelistWords,
  knownPlan,
  listedSizes,
  lineGaps,
  lineNote,
  networkChoice,
  parseGitHubRepo,
  priceWords,
  recreateForm,
  resolveTemplates,
  retentionOptions,
  setAllowCidrs,
  shellWord,
  sizeId,
  startBlocker,
  type CreateContext,
  type CreateForm,
} from './create-request'

const api: SandboxTemplate[] = [
  { ...FALLBACK_TEMPLATES.find((item) => item.slug === 'ubuntu')!, id: 'tpl_ubuntu' },
  { ...FALLBACK_TEMPLATES.find((item) => item.slug === 'rust')!, id: 'tpl_rust' },
]
const basic = getTtlOptionsForTier('basic')
const context: CreateContext = { templates: api, templatesFromApi: true, ttlOptions: basic }
const profiles = SANDBOX_MACHINE_PROFILES
const small = profiles.find((item) => item.id === 'small')!

/** A managed-cloud page as it opens, then changed. */
const form = (patch: Partial<CreateForm> = {}): CreateForm => ({
  ...initialForm({ templates: api, managedCloud: true, profiles, ttlOptions: basic, name: 'calm-fox' }),
  ...patch,
})
const request = (patch: Partial<CreateForm> = {}, ctx: CreateContext = context) => buildCreateRequest(form(patch), ctx)
const SECRET = 'tskey-auth-kTESTSECRET-do-not-leak'

describe('the plan this page may speak of', () => {
  it('is the license tier on a self-hosted gateway', () => {
    expect(knownPlan('basic', false)).toBe('basic')
    expect(knownPlan(' Pro ', false)).toBe('pro')
  })

  it('is unknown on a managed gateway, which answers "cloud" for every tenant', () => {
    expect(knownPlan('cloud', true)).toBe('')
    // Whatever the license says there, it is not the plan.
    expect(knownPlan('basic', true)).toBe('')
    // And "cloud" is no plan anywhere.
    expect(knownPlan('cloud', false)).toBe('')
    expect(knownPlan(undefined, true)).toBe('')
  })

  it('offers no retention for a plan it does not know, instead of the Free one', () => {
    expect(retentionOptions('')).toEqual([])
    expect(retentionOptions('basic')).toEqual(getTtlOptionsForTier('basic'))
    // Nothing chosen from nothing is nothing sent, in the request or in any line.
    const unknown: CreateContext = { ...context, ttlOptions: retentionOptions(knownPlan('cloud', true)) }
    const made = buildCreateRequest(initialForm({ templates: api, managedCloud: true, profiles, ttlOptions: unknown.ttlOptions, name: 'calm-fox' }), unknown)
    expect(made.idleRetentionSeconds).toBeUndefined()
    expect(idleStopWords(made, unknown)).toBe('')
    for (const parts of [createCliParts(made, unknown), createNodeParts(made), createPythonParts(made), createGoParts(made)]) {
      expect(lineText(parts)).not.toMatch(/retention/i)
    }
  })
})

describe('the sizes a managed gateway lists', () => {
  const wire = [
    { id: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 1024 },
    { id: 'small', cpu: 1, memoryMb: 1024, diskMb: 10240 },
  ]

  it('are taken whole: the listed CPU, memory and disk, never a disk of the page', () => {
    expect(listedSizes(wire)).toEqual([
      { id: 'nano', label: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 1024 },
      { id: 'small', label: 'small', cpu: 1, memoryMb: 1024, diskMb: 10240 },
    ])
    const made = initialForm({ templates: api, managedCloud: true, profiles: listedSizes(wire), ttlOptions: [], name: 'calm-fox' })
    expect(buildCreateRequest(made, { ...context, ttlOptions: [] })).toMatchObject({ cpuLimit: 1, memoryMb: 1024, diskMb: 10240 })
    expect(sizeId(made, listedSizes(wire))).toBe('small')
    // The same CPU and memory with the catalog's 20 GB is not a size this plan lists.
    expect(sizeId({ ...made, diskMb: 20480 }, listedSizes(wire))).toBe(CUSTOM_SIZE)
    expect(startBlocker({ ...made, diskMb: 20480 }, { managedCloud: true, catalog: listedSizes(wire) })).toBe(
      'Choose one of the supported fixed sandbox sizes',
    )
  })

  it('leave out a size with a figure missing, and are none when nothing came', () => {
    expect(listedSizes([...wire, { id: 'odd', cpu: 2, memoryMb: 2048, diskMb: 0 }]).map((size) => size.id)).toEqual(['nano', 'small'])
    expect(listedSizes(undefined)).toEqual([])
    expect(listedSizes([])).toEqual([])
  })

  it('are priced by their own figures', () => {
    const pricing = { enabled: true, cpuPerHourUsd: 1, memoryGbPerHourUsd: 1, diskGbPerHourUsd: 0, platformFeePerHourUsd: 0, tierMultipliers: { pro: 0.5 } } as never
    const [nano, small] = listedSizes(wire)
    expect(hourlyEstimate(small!, pricing, '')).toBeCloseTo(2)
    expect(hourlyEstimate(nano!, pricing, '')).toBeCloseTo(1)
    // An unknown plan is the list price: no discount is guessed.
    expect(hourlyEstimate(small!, pricing, knownPlan('cloud', true))).toBeCloseTo(2)
  })
})

describe('what a plan keeps', () => {
  it('offers each tier its retention, in seconds', () => {
    expect(getTtlOptionsForTier('free')).toEqual([{ value: '1d', label: '1 day', seconds: 86400 }])
    expect(getTtlOptionsForTier('basic')).toEqual([{ value: '7d', label: '7 days', seconds: 604800 }])
    expect(getTtlOptionsForTier('pro').map((option) => option.seconds)).toEqual([2592000, -1])
    expect(getTtlOptionsForTier('enterprise')).toEqual([{ value: 'never', label: 'No expiration', seconds: -1 }])
    expect(getTtlOptionsForTier('something-new')).toEqual(getTtlOptionsForTier('free'))
  })
})

describe('the page as it opens', () => {
  it('starts on Ubuntu with the name it was given and the plan retention', () => {
    const made = form()
    expect(made).toMatchObject({ name: 'calm-fox', image: 'tpl_ubuntu', ttl: '7d', timeoutSeconds: 300, networkMode: 'allow' })
    expect(made).toMatchObject({ sshEnabled: false, computerUse: false, tailscaleAuthKey: '', labels: [], mounts: [] })
  })

  it('opens a managed gateway on the largest offered size up to small', () => {
    expect(sizeId(form(), profiles)).toBe('small')
    const free = sandboxMachineProfilesForTier('free')
    const onFree = initialForm({ templates: api, managedCloud: true, profiles: free, ttlOptions: basic, name: '' })
    expect(sizeId(onFree, free)).toBe(free[free.length - 1]!.id)
  })

  it('takes the size from the template where the gateway takes any size', () => {
    const made = initialForm({ templates: api, managedCloud: false, profiles, ttlOptions: basic, name: '' })
    expect(made).toMatchObject({ cpu: 1, memoryMb: 512, diskMb: 1024 })
  })

  it('falls back to the first image when there is no Ubuntu', () => {
    const made = initialForm({ templates: [api[1]!], managedCloud: true, profiles, ttlOptions: basic, name: '' })
    expect(made.image).toBe('tpl_rust')
  })
})

describe('picking a template', () => {
  const rust = api[1]!

  it('brings its timeout and network rule, and leaves a managed size alone', () => {
    const made = applyTemplate(form({ networkMode: 'whitelist' }), rust, true)
    expect(made).toMatchObject({ image: 'tpl_rust', timeoutSeconds: 600, networkMode: 'allow', cpu: small.cpu, memoryMb: small.memoryMb })
  })

  it('brings its size where the gateway takes any size', () => {
    expect(applyTemplate(form(), rust, false)).toMatchObject({ cpu: 2, memoryMb: 1024, diskMb: 2048 })
  })

  it('fills what a template leaves empty', () => {
    const bare = { ...rust, cpuLimit: 0, memoryMb: 0, diskMb: 0, timeoutSeconds: 0, networkMode: '' }
    expect(applyTemplate(form(), bare, false)).toMatchObject({
      cpu: 1,
      memoryMb: 512,
      diskMb: 1024,
      timeoutSeconds: 300,
      networkMode: 'deny',
    })
  })
})

describe('the image that is sent', () => {
  it('sends the template id and its image when the gateway listed the templates', () => {
    expect(request()).toMatchObject({ templateId: 'tpl_ubuntu', image: 'ghcr.io/everstacklabs/sandbox:fullstack' })
  })

  it('sends only the image when the templates are the fallback list', () => {
    const { templates, fromApi } = resolveTemplates([])
    expect(fromApi).toBe(false)
    expect(resolveTemplates(undefined).templates).toBe(FALLBACK_TEMPLATES)
    const made = buildCreateRequest(form({ image: 'tpl_python' }), { ...context, templates, templatesFromApi: fromApi })
    expect(made.templateId).toBeUndefined()
    expect(made.image).toBe('ghcr.io/everstacklabs/sandbox:python')
  })

  it('uses the listed templates when there are any', () => {
    expect(resolveTemplates(api)).toEqual({ templates: api, fromApi: true })
  })

  it('sends a custom image trimmed, and no template id', () => {
    const made = request({ image: CUSTOM_IMAGE, customImage: '  ubuntu:22.04 ' })
    expect(made.templateId).toBeUndefined()
    expect(made.image).toBe('ubuntu:22.04')
  })
})

describe('the name', () => {
  it('is trimmed, and left out when empty', () => {
    expect(request({ name: '  my box ' }).name).toBe('my box')
    expect(request({ name: '   ' }).name).toBeUndefined()
  })
})

describe('the size', () => {
  it('clamps CPU, memory and disk to what the gateway takes', () => {
    expect(request({ cpu: 0.1, memoryMb: 1, diskMb: 1 })).toMatchObject({ cpuLimit: 0.5, memoryMb: 128, diskMb: 256 })
    // 8 vCPU and 8192 MB are the most the gateway's create handler takes; more would be ignored.
    expect(request({ cpu: 99, memoryMb: 1e9, diskMb: 1e9 })).toMatchObject({ cpuLimit: 8, memoryMb: 8192, diskMb: 1048576 })
    expect(request({ cpu: Number.NaN }).cpuLimit).toBe(0.5)
    expect(clamp(5, 1, 10)).toBe(5)
  })

  it('never sends a machine class or an auto-stop', () => {
    expect(request()).not.toHaveProperty('machineClass')
    expect(request()).not.toHaveProperty('autoStopInterval')
    expect(request()).not.toHaveProperty('tenantId')
  })

  it('knows an offered size from a custom one', () => {
    expect(sizeId({ cpu: small.cpu, memoryMb: small.memoryMb, diskMb: small.diskMb }, profiles)).toBe('small')
    expect(sizeId({ cpu: 3, memoryMb: 1000, diskMb: 5000 }, profiles)).toBe(CUSTOM_SIZE)
  })

  it('refuses a custom size on a managed gateway, and takes it elsewhere', () => {
    const odd = form({ cpu: 3, memoryMb: 1000, diskMb: 5000 })
    expect(startBlocker(odd, { managedCloud: true, catalog: profiles })).toBe('Choose one of the supported fixed sandbox sizes')
    expect(startBlocker(odd, { managedCloud: false, catalog: profiles })).toBe('')
    expect(startBlocker(form(), { managedCloud: true, catalog: profiles })).toBe('')
  })

  it('refuses a custom image with no name', () => {
    expect(startBlocker(form({ image: CUSTOM_IMAGE, customImage: ' ' }), { managedCloud: false, catalog: profiles })).not.toBe('')
  })
})

describe('the command timeout', () => {
  it('defaults to five minutes and is clamped to 30 seconds to an hour', () => {
    expect(request().timeoutSeconds).toBe(300)
    expect(request({ timeoutSeconds: 5 }).timeoutSeconds).toBe(30)
    expect(request({ timeoutSeconds: 99999 }).timeoutSeconds).toBe(3600)
  })
})

describe('the network', () => {
  it('sends the mode as chosen', () => {
    for (const mode of ['allow', 'deny', 'whitelist']) expect(request({ networkMode: mode }).networkMode).toBe(mode)
  })

  it('never sends a host list: the create call has no field for one', () => {
    for (const mode of ['allow', 'deny', 'whitelist']) {
      expect(request({ networkMode: mode, keptWhitelist: mode === 'whitelist' })).not.toHaveProperty('allowedHosts')
    }
  })

  it('offers allow-listed hosts only to a copy of a sandbox that was on it', () => {
    // A new sandbox cannot be put on it.
    expect(chooseNetwork(form(), 'whitelist')).toEqual(form())
    // A copy can leave it and come back.
    const copy = form({ networkMode: 'whitelist', keptWhitelist: true })
    const left = chooseNetwork(copy, 'allow')
    expect(left).toMatchObject({ networkMode: 'allow', keptWhitelist: true })
    expect(chooseNetwork(left, 'whitelist')).toMatchObject({ networkMode: 'whitelist', networkBlockAll: false })
  })

  it('says where an allow-listed network came from, and that the list stays behind', () => {
    expect(keptWhitelistWords({ keptWhitelist: true }, 'keen-owl')).toBe('kept from keen-owl')
    expect(keptWhitelistWords({ keptWhitelist: true }, 'keen-owl', true)).toBe('kept from keen-owl; its host list is not copied')
    expect(keptWhitelistWords({ keptWhitelist: true }, undefined, true)).toBe('kept from the sandbox you are copying; its host list is not copied')
    expect(keptWhitelistWords({ keptWhitelist: false })).toBe('set by the image')
  })

  it('sends private ranges only while all egress is blocked', () => {
    const cidrs = ['10.0.0.0/8', '192.168.1.5/32']
    expect(request({ networkBlockAll: true, allowCidrs: cidrs })).toMatchObject({ networkBlockAll: true, networkAllowCidrs: cidrs })
    const open = request({ networkBlockAll: false, allowCidrs: cidrs })
    expect(open.networkBlockAll).toBeUndefined()
    expect(open.networkAllowCidrs).toBeUndefined()
    expect(request({ networkBlockAll: true, allowCidrs: [] }).networkAllowCidrs).toBeUndefined()
  })

  it('takes a range that looks like one, once, up to ten', () => {
    expect(isLikelyCidr('10.0.0.0/8')).toBe(true)
    expect(isLikelyCidr(' 192.168.1.5/32 ')).toBe(true)
    for (const bad of ['10.0.0.0', '10.0.0/8', 'fd00::/8', 'example.com', '10.0.0.0/123']) expect(isLikelyCidr(bad)).toBe(false)
    expect(addCidr([], ' 10.0.0.0/8 ')).toEqual(['10.0.0.0/8'])
    expect(addCidr(['10.0.0.0/8'], '10.0.0.0/8')).toEqual(['10.0.0.0/8'])
    expect(addCidr([], 'nope')).toEqual([])
    const full = Array.from({ length: 10 }, (_, i) => `10.0.${i}.0/24`)
    expect(addCidr(full, '10.9.9.0/24')).toBe(full)
    expect(request({ networkBlockAll: true, allowCidrs: [...full, '10.9.9.0/24'] }).networkAllowCidrs).toHaveLength(10)
  })

  it('reads the three choices from the mode, and blocked egress as no internet', () => {
    expect(networkChoice({ networkMode: 'allow', networkBlockAll: false })).toBe('allow')
    expect(networkChoice({ networkMode: 'whitelist', networkBlockAll: false })).toBe('whitelist')
    expect(networkChoice({ networkMode: 'deny', networkBlockAll: false })).toBe('none')
    expect(networkChoice({ networkMode: 'allow', networkBlockAll: true })).toBe('none')
  })

  it('makes no internet the deny mode, blocking all egress only for private ranges', () => {
    expect(chooseNetwork(form(), 'none')).toMatchObject({ networkMode: 'deny', networkBlockAll: false })
    const ranged = setAllowCidrs(chooseNetwork(form(), 'none'), ['10.0.0.0/8'])
    expect(ranged).toMatchObject({ networkMode: 'deny', networkBlockAll: true })
    expect(setAllowCidrs(ranged, [])).toMatchObject({ networkBlockAll: false })
    // Leaving for another choice stops sending the ranges; coming back sends them again.
    const left = chooseNetwork(ranged, 'allow')
    expect(buildCreateRequest(left, context)).toMatchObject({ networkMode: 'allow' })
    expect(buildCreateRequest(left, context).networkAllowCidrs).toBeUndefined()
    expect(buildCreateRequest(chooseNetwork(left, 'none'), context)).toMatchObject({ networkBlockAll: true, networkAllowCidrs: ['10.0.0.0/8'] })
  })

  it('sends ranges with a mode that has a network to filter, and plain no internet as deny', () => {
    // On deny the backends attach no network at all, so a range could never be reached.
    const ranged = setAllowCidrs(chooseNetwork(form(), 'none'), ['10.0.0.0/8'])
    expect(buildCreateRequest(ranged, context)).toMatchObject({ networkMode: 'allow', networkBlockAll: true, networkAllowCidrs: ['10.0.0.0/8'] })
    const plain = buildCreateRequest(chooseNetwork(form(), 'none'), context)
    expect(plain.networkMode).toBe('deny')
    expect(plain.networkBlockAll).toBeUndefined()
    expect(plain.networkAllowCidrs).toBeUndefined()
    // The last range taken away is plain no internet again.
    expect(buildCreateRequest(setAllowCidrs(ranged, []), context).networkMode).toBe('deny')
    // A template picked under a live block-all cannot bring deny back beside the ranges.
    const rust = { ...api[1]!, networkMode: 'deny' }
    expect(buildCreateRequest(applyTemplate(ranged, rust, true), context)).toMatchObject({ networkMode: 'allow', networkBlockAll: true })
    // Blocked egress with no ranges has nothing to reach, so deny stays deny.
    expect(request({ networkMode: 'deny', networkBlockAll: true, allowCidrs: [] }).networkMode).toBe('deny')
  })
})

describe('retention', () => {
  it('sends the chosen option in seconds, -1 for no expiration', () => {
    expect(request().idleRetentionSeconds).toBe(604800)
    const pro: CreateContext = { ...context, ttlOptions: getTtlOptionsForTier('pro') }
    expect(request({ ttl: '30d' }, pro).idleRetentionSeconds).toBe(2592000)
    expect(request({ ttl: 'never' }, pro).idleRetentionSeconds).toBe(-1)
    expect(request({ ttl: 'gone' }, pro).idleRetentionSeconds).toBeUndefined()
  })

  it('says when an idle sandbox stops from the retention that is sent, never a figure of its own', () => {
    // The gateway stops an idle sandbox at the retention, on either of its lifecycles.
    expect(idleStopWords(request(), context)).toBe('Stops after 7 days idle.')
    const free: CreateContext = { ...context, ttlOptions: getTtlOptionsForTier('free') }
    expect(idleStopWords(request({ ttl: '1d' }, free), free)).toBe('Stops after 1 day idle.')
    const pro: CreateContext = { ...context, ttlOptions: getTtlOptionsForTier('pro') }
    expect(idleStopWords(request({ ttl: '30d' }, pro), pro)).toBe('Stops after 30 days idle.')
    // No expiration is never stopped on one lifecycle and slept on the other: nothing is claimed.
    expect(idleStopWords(request({ ttl: 'never' }, pro), pro)).toBe('')
    expect(idleStopWords({}, context)).toBe('')
    expect(idleStopWords({ idleRetentionSeconds: 5400 }, context)).toBe('Stops after 90 minutes idle.')
  })
})

describe('the switches, the key and the labels', () => {
  it('sends SSH and the desktop only when on', () => {
    expect(request().sshEnabled).toBeUndefined()
    expect(request().computerUse).toBeUndefined()
    expect(request({ sshEnabled: true, computerUse: true })).toMatchObject({ sshEnabled: true, computerUse: true })
  })

  it('sends the tailnet key trimmed, and nothing for none', () => {
    expect(request({ tailscaleAuthKey: ` ${SECRET} ` }).tailscaleAuthKey).toBe(SECRET)
    expect(request({ tailscaleAuthKey: '  ' }).tailscaleAuthKey).toBeUndefined()
  })

  it('sends labels under their trimmed keys', () => {
    const labels = addLabel(addLabel([], ' team ', 'growth'), 'env', '')
    expect(labels).toEqual([
      { key: 'team', value: 'growth' },
      { key: 'env', value: '' },
    ])
    expect(addLabel(labels, '  ', 'x')).toBe(labels)
    expect(request({ labels }).labels).toEqual({ team: 'growth', env: '' })
    expect(request({ labels: [{ key: ' ', value: 'x' }] }).labels).toBeUndefined()
    expect(request().labels).toBeUndefined()
  })
})

describe('the repository', () => {
  it('reads owner/repo and GitHub addresses', () => {
    expect(parseGitHubRepo('acme/storefront')).toEqual({ owner: 'acme', repo: 'storefront', fullName: 'acme/storefront' })
    expect(parseGitHubRepo(' https://github.com/acme/storefront.git ')?.fullName).toBe('acme/storefront')
    expect(parseGitHubRepo('https://github.com/acme/storefront/')?.repo).toBe('storefront')
    expect(parseGitHubRepo('acme')).toBeNull()
    expect(parseGitHubRepo('')).toBeNull()
  })

  it('sends the address and branch trimmed, and the installation only when it is one', () => {
    const made = request({ gitRepoUrl: ' acme/storefront ', gitBranch: ' main ', gitInstallationId: '42' })
    expect(made).toMatchObject({ gitRepoUrl: 'acme/storefront', gitBranch: 'main', gitInstallationId: 42 })
    const none = request({ gitInstallationId: '' })
    expect(none.gitRepoUrl).toBeUndefined()
    expect(none.gitBranch).toBeUndefined()
    expect(none.gitInstallationId).toBeUndefined()
    expect(request({ gitInstallationId: '0' }).gitInstallationId).toBeUndefined()
    expect(request({ gitInstallationId: 'abc' }).gitInstallationId).toBeUndefined()
  })
})

describe('storage', () => {
  it('sends a mount only with its bucket and where to put it', () => {
    const mounts = [
      { ...emptyMount(), bucket: ' acme-data ', mountPath: ' /mnt/data ', subpath: ' logs ', readOnly: true },
      { ...emptyMount(), bucket: 'no-path' },
      { ...emptyMount(), mountPath: '/no-bucket' },
    ]
    expect(request({ mounts }).mounts).toEqual([
      { type: 's3', bucket: 'acme-data', mountPath: '/mnt/data', endpoint: undefined, subpath: 'logs', readOnly: true },
    ])
    expect(request({ mounts: [emptyMount()] }).mounts).toBeUndefined()
  })

  it('sends another endpoint only for S3 and R2', () => {
    const at = (type: string) =>
      request({ mounts: [{ type, bucket: 'b', mountPath: '/m', endpoint: ' https://x.r2.cloudflarestorage.com ' }] }).mounts![0]!
    expect(at('r2').endpoint).toBe('https://x.r2.cloudflarestorage.com')
    expect(at('s3').endpoint).toBe('https://x.r2.cloudflarestorage.com')
    expect(at('gcs').endpoint).toBeUndefined()
    expect(at('azure').endpoint).toBeUndefined()
  })
})

describe('starting another like an existing sandbox', () => {
  const source = {
    image: 'ghcr.io/acme/app:1.4',
    name: 'keen-owl',
    sshEnabled: true,
    config: {
      cpu_limit: 2,
      memory_mb: 2048,
      disk_mb: 20480,
      timeout_seconds: 900,
      network_mode: 'whitelist',
      allowed_hosts: ['github.com'],
      network_block_all: true,
      network_allow_cidrs: ['10.0.0.0/8'],
      computer_use: true,
      git_repo_url: 'acme/storefront',
      git_branch: 'main',
      git_installation_id: 42,
      labels: { team: 'growth' },
    },
  }

  it('copies the image as a custom image and everything it is told about', () => {
    expect(recreateForm(form(), source)).toMatchObject({
      image: CUSTOM_IMAGE,
      customImage: 'ghcr.io/acme/app:1.4',
      name: 'keen-owl (edited)',
      cpu: 2,
      memoryMb: 2048,
      diskMb: 20480,
      timeoutSeconds: 900,
      networkMode: 'whitelist',
      keptWhitelist: true,
      sshEnabled: true,
      networkBlockAll: true,
      allowCidrs: ['10.0.0.0/8'],
      computerUse: true,
      gitRepoUrl: 'acme/storefront',
      gitBranch: 'main',
      gitInstallationId: '42',
    })
  })

  it('keeps the allow-list mode of the original, without its hosts, and only then', () => {
    const copy = recreateForm(form(), source)
    expect(copy).toMatchObject({ networkMode: 'whitelist', keptWhitelist: true })
    expect(copy).not.toHaveProperty('allowedHosts')
    expect(buildCreateRequest({ ...copy, networkBlockAll: false }, context)).toMatchObject({ networkMode: 'whitelist' })
    expect(recreateForm(form(), { image: 'node:22', config: { network_mode: 'deny' } }).keptWhitelist).toBe(false)
  })

  it('does not give a copy of a sandbox on deny a network: ranges beside deny never worked', () => {
    const made = recreateForm(form(), {
      image: 'node:22',
      config: { network_mode: 'deny', network_block_all: true, network_allow_cidrs: ['10.0.0.0/8'] },
    })
    expect(made).toMatchObject({ networkMode: 'deny', networkBlockAll: false, allowCidrs: [] })
    const sent = buildCreateRequest(made, context)
    expect(sent.networkMode).toBe('deny')
    expect(sent.networkBlockAll).toBeUndefined()
    expect(sent.networkAllowCidrs).toBeUndefined()
  })

  it('brings a size down to the most the gateway gives', () => {
    const made = recreateForm(form(), { image: 'node:22', config: { cpu_limit: 12, memory_mb: 16384, disk_mb: 40960 } })
    expect(made).toMatchObject({ cpu: 8, memoryMb: 8192, diskMb: 40960 })
  })

  it('reads the camelCase spellings too', () => {
    const made = recreateForm(form(), {
      image: '',
      config: { image: 'node:22', cpuLimit: 4, memoryMb: 4096, networkMode: 'deny', gitRepoUrl: 'a/b', computerUse: true },
    })
    expect(made).toMatchObject({ customImage: 'node:22', cpu: 4, memoryMb: 4096, networkMode: 'deny', gitRepoUrl: 'a/b', computerUse: true })
  })

  it('does not copy labels, mounts, the tailnet key or retention', () => {
    const made = recreateForm(form({ ttl: '7d' }), source)
    expect(made).toMatchObject({ labels: [], mounts: [], tailscaleAuthKey: '', ttl: '7d' })
  })

  it('keeps what the page had where the sandbox says nothing, or says zero', () => {
    const made = recreateForm(form(), { image: '', config: { cpu_limit: 0, memory_mb: -1, timeout_seconds: 0 } })
    expect(made).toEqual(form())
  })

  it('loses nothing of a mode that had all egress blocked on top', () => {
    const made = recreateForm(form(), { image: 'x', config: { network_mode: 'allow', network_block_all: true } })
    expect(networkChoice(made)).toBe('none')
    expect(buildCreateRequest(made, context)).toMatchObject({ networkMode: 'allow', networkBlockAll: true })
  })
})

describe('the estimate', () => {
  const pricing = resolveSandboxPricing(undefined)

  it('adds CPU, memory, disk beyond what is included and the fee, times the plan multiplier', () => {
    const size = { cpu: 2, memoryMb: 2048, diskMb: 30 * 1024 }
    const raw = 2 * pricing.cpuPerHourUsd + 2 * pricing.memoryGbPerHourUsd + 10 * pricing.diskGbPerHourUsd + pricing.platformFeePerHourUsd
    expect(hourlyEstimate(size, pricing, 'basic')).toBeCloseTo(raw, 10)
    expect(hourlyEstimate(size, pricing, 'pro')).toBeCloseTo(raw * 0.93, 10)
    expect(hourlyEstimate(size, pricing, 'enterprise')).toBeCloseTo(raw * 0.88, 10)
    expect(hourlyEstimate(size, pricing, 'unheard-of')).toBeCloseTo(raw, 10)
    for (const pro of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
      expect(hourlyEstimate(size, { ...pricing, tierMultipliers: { pro } }, 'pro')).toBeCloseTo(raw, 10)
    }
  })

  it('is nothing where pricing is off', () => {
    expect(hourlyEstimate({ cpu: 2, memoryMb: 2048, diskMb: 20480 }, { ...pricing, enabled: false }, 'basic')).toBe(0)
  })

  it('reads as money, and never as a zero', () => {
    expect(priceWords(0.0666, 'USD')).toBe('$0.0666')
    expect(priceWords(0.0666 * 0.93, 'USD')).toBe('$0.061938')
    expect(priceWords(0.0000001, 'USD')).toBe('<$0.000001')
    expect(priceWords(1.5, 'USD')).toBe('$1.50')
    expect(priceWords(0.0042, 'USD')).toBe('$0.0042')
    expect(priceWords(0.5, 'EUR')).toBe('EUR 0.50')
    expect(priceWords(0, 'USD')).toBe('')
  })
})

describe('the evs command', () => {
  const cli = (patch: Partial<CreateForm> = {}, ctx: CreateContext = context) => lineText(createCliParts(request(patch, ctx), ctx))

  it('says the name, the template by slug, the size and the network rule', () => {
    expect(cli()).toBe(
      `evs sandbox create --name calm-fox --template ubuntu --cpu ${small.cpu} --memory-mb ${small.memoryMb} --disk-mb ${small.diskMb} --network-mode allow --idle-retention-seconds 604800`,
    )
  })

  it('leaves out only what the template gives anyway', () => {
    const line = cli({ diskMb: 1024 })
    expect(line).not.toContain('--disk-mb')
    expect(line).not.toContain('--timeout-seconds')
    expect(cli({ timeoutSeconds: 900 })).toContain('--timeout-seconds 900')
  })

  it('always says the retention the request carries: left out, the gateway uses a figure of its own', () => {
    expect(cli()).toContain('--idle-retention-seconds 604800')
    const pro: CreateContext = { ...context, ttlOptions: getTtlOptionsForTier('pro') }
    // The first option of a plan is not what the gateway does without the flag.
    expect(cli({ ttl: '30d' }, pro)).toContain('--idle-retention-seconds 2592000')
    expect(cli({ ttl: 'never' }, pro)).toContain('--idle-retention-seconds -1')
    for (const tier of ['free', 'basic', 'pro', 'enterprise']) {
      const ctx: CreateContext = { ...context, ttlOptions: getTtlOptionsForTier(tier) }
      const sent = request({ ttl: ctx.ttlOptions[0]!.value }, ctx)
      expect(lineText(createCliParts(sent, ctx))).toContain(`--idle-retention-seconds ${sent.idleRetentionSeconds}`)
    }
    // Nothing asked for is nothing said.
    expect(cli({ ttl: 'gone' }, pro)).not.toContain('--idle-retention-seconds')
  })

  it('never opens up a sandbox whose egress is blocked: the nearest the CLI has is deny', () => {
    const ranged = cli({ networkMode: 'deny', networkBlockAll: true, allowCidrs: ['10.0.0.0/8'] })
    expect(ranged).toContain('--network-mode deny')
    expect(ranged).not.toContain('--network-mode allow')
    expect(ranged).not.toContain('10.0.0.0/8')
    expect(cli({ networkMode: 'allow', networkBlockAll: true })).toContain('--network-mode deny')
  })

  it('names a custom image, and a fallback template by its image', () => {
    expect(cli({ image: CUSTOM_IMAGE, customImage: 'ubuntu:22.04' })).toContain('--image ubuntu:22.04 ')
    expect(cli({ image: CUSTOM_IMAGE, customImage: 'ubuntu:22.04' })).not.toContain('--template')
    const offline: CreateContext = { ...context, templates: FALLBACK_TEMPLATES, templatesFromApi: false }
    expect(cli({}, offline)).toContain('--image ghcr.io/everstacklabs/sandbox:fullstack')
  })

  it('says the repository, branch, installation and SSH', () => {
    const line = cli({ gitRepoUrl: 'acme/storefront', gitBranch: 'main', gitInstallationId: '42', sshEnabled: true })
    expect(line).toContain('--git-repo-url acme/storefront --git-branch main --git-installation-id 42 --ssh-enabled')
  })

  it('quotes what a shell would split or expand', () => {
    expect(shellWord('calm-fox')).toBe('calm-fox')
    expect(shellWord('ghcr.io/acme/app:1.4@sha256')).toBe('ghcr.io/acme/app:1.4@sha256')
    expect(shellWord('keen-owl (edited)')).toBe(`'keen-owl (edited)'`)
    expect(shellWord(`it's $HOME`)).toBe(`'it'\\''s $HOME'`)
    expect(cli({ name: 'keen-owl (edited)' })).toContain(`--name 'keen-owl (edited)' `)
  })

  it('only ever uses flags evs sandbox create has', () => {
    const real = [
      '--name',
      '--template',
      '--image',
      '--cpu',
      '--memory-mb',
      '--disk-mb',
      '--timeout-seconds',
      '--network-mode',
      '--idle-retention-seconds',
      '--git-repo-url',
      '--git-branch',
      '--git-installation-id',
      '--ssh-enabled',
      '--coding-agent',
    ]
    const everything = cli({
      image: CUSTOM_IMAGE,
      customImage: 'ubuntu:22.04',
      timeoutSeconds: 900,
      networkMode: 'whitelist',
      keptWhitelist: true,
      networkBlockAll: true,
      allowCidrs: ['10.0.0.0/8'],
      sshEnabled: true,
      computerUse: true,
      tailscaleAuthKey: SECRET,
      labels: [{ key: 'team', value: 'growth' }],
      gitRepoUrl: 'acme/storefront',
      gitBranch: 'main',
      gitInstallationId: '42',
      mounts: [{ ...emptyMount(), bucket: 'acme-data', mountPath: '/mnt/data' }],
      codingAgent: 'claude',
    })
    const used = everything.match(/--[a-z-]+/g) ?? []
    expect(used.length).toBeGreaterThan(8)
    for (const flag of used) expect(real).toContain(flag)
  })

  it('points each value at the row that changes it', () => {
    const fields = createCliParts(request({ sshEnabled: true, gitRepoUrl: 'a/b' }), context).flatMap((part) => (part.field ? [part.field] : []))
    expect(fields).toEqual(['name', 'image', 'size', 'network', 'kept', 'code'])
  })
})

describe('what a line cannot say', () => {
  const hosted: Partial<CreateForm> = {
    networkMode: 'whitelist',
    keptWhitelist: true,
    labels: [{ key: 'team', value: 'growth' }],
    mounts: [{ ...emptyMount(), bucket: 'acme-data', mountPath: '/mnt/data' }],
  }
  const full = request(hosted)

  it('is nothing for a request the CLI can write in full', () => {
    expect(lineGaps(request())).toEqual([])
    expect(lineNote(request(), 'cli')).toBe('')
    expect(lineNote(request(), 'python')).toBe('')
  })

  it('names what the CLI has no flag for and the SDK calls carry', () => {
    expect(lineGaps(full)).toEqual(['storage', 'labels'])
    expect(lineNote(full, 'cli')).toContain("The CLI can't set storage or labels yet. The Node, Python and Go calls include them.")
    expect(lineNote(request({ computerUse: true }), 'cli')).toBe(
      "The CLI can't set the desktop yet. The Node, Python and Go calls include it.",
    )
    const all = request({ ...hosted, computerUse: true, tailscaleAuthKey: SECRET, networkBlockAll: true })
    expect(lineNote(all, 'cli')).toContain("can't set private ranges, storage, the desktop, the tailnet key or labels yet")
  })

  it('keeps a copied allow-list mode in every line, and says nothing about hosts', () => {
    expect(lineText(createCliParts(full, context))).toContain('--network-mode whitelist')
    expect(lineText(createPythonParts(full))).toContain('network_mode="whitelist"')
    for (const lang of ['cli', 'node', 'python', 'go'] as const) expect(lineNote(full, lang)).not.toMatch(/host/i)
    for (const lang of ['node', 'python', 'go'] as const) expect(lineNote(full, lang)).toBe('')
    for (const parts of [createNodeParts(full), createPythonParts(full), createGoParts(full), createCliParts(full, context)]) {
      expect(lineText(parts)).not.toMatch(/allowed.?hosts/i)
    }
  })
})

describe('the SDK calls', () => {
  const everything = request({
    timeoutSeconds: 900,
    networkMode: 'deny',
    networkBlockAll: true,
    allowCidrs: ['10.0.0.0/8'],
    sshEnabled: true,
    computerUse: true,
    tailscaleAuthKey: SECRET,
    labels: [{ key: 'team', value: 'growth' }],
    gitRepoUrl: 'acme/storefront',
    gitBranch: 'main',
    gitInstallationId: '42',
    mounts: [{ type: 'r2', bucket: 'acme-data', mountPath: '/mnt/data', subpath: 'logs', endpoint: 'https://x.example', readOnly: true }],
  })

  it('is the Python call with every field under its API name', () => {
    const code = lineText(createPythonParts(everything))
    expect(code).toContain('client.agents.sandboxes.create(\n    name="calm-fox",\n    template_id="tpl_ubuntu",')
    expect(code).toContain(`cpu_limit=${small.cpu}, memory_mb=${small.memoryMb}, disk_mb=${small.diskMb},`)
    expect(code).toContain('timeout_seconds=900,')
    expect(code).toContain('network_mode="allow", network_block_all=True, network_allow_cidrs=["10.0.0.0/8"],')
    expect(code).toContain('idle_retention_seconds=604800,')
    expect(code).toContain('git_repo_url="acme/storefront", git_branch="main", git_installation_id=42,')
    expect(code).toContain('ssh_enabled=True,')
    expect(code).toContain('computer_use=True,')
    expect(code).toContain(
      'mounts=[{"type": "r2", "bucket": "acme-data", "mount_path": "/mnt/data", "subpath": "logs", "endpoint": "https://x.example", "read_only": True}],',
    )
    expect(code).toContain('labels={"team": "growth"},')
    expect(code.endsWith(',\n)')).toBe(true)
  })

  it('is the Node call on the typed client: generated names, bigint for 64-bit numbers, no session', () => {
    const code = lineText(createNodeParts(everything))
    expect(code).toContain('const sandbox = await client.agents.sandboxes.create({\n  name: "calm-fox",\n  templateId: "tpl_ubuntu",')
    expect(code).toContain(`cpuLimit: ${small.cpu}, memoryMb: ${small.memoryMb}n, diskMb: ${small.diskMb}n,`)
    expect(code).toContain('networkMode: "allow", networkBlockAll: true, networkAllowCidrs: ["10.0.0.0/8"],')
    expect(code).toContain('gitRepoUrl: "acme/storefront", gitBranch: "main", gitInstallationId: 42n,')
    expect(code).toContain('sshEnabled: true,')
    expect(code).toContain('computerUse: true,')
    expect(code).toContain(
      'mounts: [{ type: "r2", bucket: "acme-data", mountPath: "/mnt/data", subpath: "logs", endpoint: "https://x.example", readOnly: true }],',
    )
    expect(code).toContain('labels: { "team": "growth" },')
    expect(code).not.toMatch(/session/i)
    expect(code).not.toMatch(/\b[a-z]+_[a-z_]+:/)
    expect(code.endsWith(',\n});')).toBe(true)
  })

  it('is the Go call with every field under its API name', () => {
    const code = lineText(createGoParts(everything))
    expect(code).toContain('client.Agents.Sandboxes.Create(context.Background(), map[string]any{\n\t"name": "calm-fox",\n\t"template_id": "tpl_ubuntu",')
    expect(code).toContain(`"cpu_limit": ${small.cpu}, "memory_mb": ${small.memoryMb}, "disk_mb": ${small.diskMb},`)
    expect(code).toContain('"network_mode": "allow", "network_block_all": true, "network_allow_cidrs": []string{"10.0.0.0/8"},')
    expect(code).toContain('"git_installation_id": 42,')
    expect(code).toContain('"mounts": []map[string]any{{"type": "r2", "bucket": "acme-data", "mount_path": "/mnt/data", "subpath": "logs", "endpoint": "https://x.example", "read_only": true}},')
    expect(code).toContain('"labels": map[string]string{"team": "growth"},')
    expect(code.endsWith(',\n})')).toBe(true)
  })

  it('sends a custom image as the image', () => {
    const custom = request({ image: CUSTOM_IMAGE, customImage: 'ubuntu:22.04' })
    expect(lineText(createPythonParts(custom))).toContain('image="ubuntu:22.04"')
    expect(lineText(createPythonParts(custom))).not.toContain('template_id')
  })

  it('leaves out what the request does not set', () => {
    const code = lineText(createPythonParts(request()))
    for (const absent of ['ssh_enabled', 'computer_use', 'mounts', 'labels', 'git_', 'tailscale', 'network_block_all', 'import os']) {
      expect(code).not.toContain(absent)
    }
  })

  it('points each line at the row that changes it', () => {
    const rows = (parts: { field?: string }[]) => [...new Set(parts.flatMap((part) => (part.field ? [part.field] : [])))]
    const fields = rows(createPythonParts(everything))
    expect(fields).toEqual(['name', 'image', 'size', 'commands', 'network', 'kept', 'code', 'ssh', 'desktop', 'tailnet', 'storage', 'labels'])
    expect(rows(createGoParts(everything))).toEqual(fields)
    expect(rows(createNodeParts(everything))).toEqual(fields)
    // A value is a piece of its own; the size is one piece, as on the page.
    const texts = createPythonParts(everything).filter((part) => part.field).map((part) => part.text)
    expect(texts).toContain('"calm-fox"')
    expect(texts).toContain(`cpu_limit=${small.cpu}, memory_mb=${small.memoryMb}, disk_mb=${small.diskMb}`)
  })
})

describe('secrets', () => {
  const secret = request({
    tailscaleAuthKey: SECRET,
    labels: [{ key: 'team', value: 'growth' }],
    mounts: [{ ...emptyMount(), bucket: 'acme-data', mountPath: '/mnt/data' }],
  })

  it('sends the tailnet key in the request', () => {
    expect(secret.tailscaleAuthKey).toBe(SECRET)
  })

  it('never writes the tailnet key into a line, in any language', () => {
    for (const lang of ['cli', 'node', 'python', 'go'] as const) {
      const code = lineText(createParts(secret, context, lang))
      expect(code).not.toContain(SECRET)
      expect(code).not.toContain('tskey')
      expect(lineNote(secret, lang)).not.toContain(SECRET)
    }
  })

  it('reads the key from the environment in each SDK call', () => {
    expect(lineText(createPythonParts(secret))).toContain('tailscale_auth_key=os.environ["TAILSCALE_AUTH_KEY"],')
    expect(lineText(createPythonParts(secret)).startsWith('import os\nfrom everstack import Everstack')).toBe(true)
    expect(lineText(createNodeParts(secret))).toContain('tailscaleAuthKey: process.env.TAILSCALE_AUTH_KEY,')
    expect(lineText(createGoParts(secret))).toContain('"tailscale_auth_key": os.Getenv("TAILSCALE_AUTH_KEY"),')
  })

  it('has no flag for it, and says so', () => {
    expect(lineText(createCliParts(secret, context))).not.toMatch(/tailscale|tailnet/i)
    expect(lineNote(secret, 'cli')).toContain('the tailnet key')
  })
})

describe('the coding agent', () => {
  const agents: SandboxCodingAgent[] = [
    { id: 'claude', name: 'Claude Code', vendor: 'Anthropic', loginHint: 'Sign in with your Claude account when it starts.', recommendedMemoryMb: 1024 },
    // An int64 in protobuf JSON can arrive as a string.
    { id: 'codex', name: 'Codex', vendor: 'OpenAI', loginHint: 'Run `codex login --device-auth` to sign in.', recommendedMemoryMb: '2048' },
  ]

  it('opens on none, a plain shell, and sends nothing for it', () => {
    expect(form().codingAgent).toBe('')
    expect(JSON.parse(JSON.stringify(request()))).not.toHaveProperty('codingAgent')
  })

  it('sends the picked agent by its id', () => {
    expect(request({ codingAgent: 'claude' }).codingAgent).toBe('claude')
  })

  it('finds a listed agent whatever its case or spacing, and nothing for an unknown id', () => {
    expect(findCodingAgent(' Codex ', agents)?.id).toBe('codex')
    expect(findCodingAgent('aider', agents)).toBeUndefined()
    expect(findCodingAgent('', agents)).toBeUndefined()
  })

  it('carries over the agent of a copied sandbox when this gateway lists it', () => {
    expect(recreateForm(form(), { image: 'x', config: { coding_agent: 'codex' } }, agents).codingAgent).toBe('codex')
    expect(recreateForm(form(), { image: 'x', config: { codingAgent: 'claude' } }, agents).codingAgent).toBe('claude')
  })

  it('drops an agent the gateway does not list, since it would refuse the id', () => {
    expect(recreateForm(form(), { image: 'x', config: { coding_agent: 'aider' } }, agents).codingAgent).toBe('')
    // An older gateway lists none, so there is nothing to carry it to.
    expect(recreateForm(form(), { image: 'x', config: { coding_agent: 'codex' } }).codingAgent).toBe('')
  })

  it('is in each SDK call under its API name, right after the image, and points at its row', () => {
    const picked = request({ codingAgent: 'codex' })
    expect(lineText(createPythonParts(picked))).toContain('template_id="tpl_ubuntu",\n    coding_agent="codex",')
    expect(lineText(createNodeParts(picked))).toContain('templateId: "tpl_ubuntu",\n  codingAgent: "codex",')
    expect(lineText(createGoParts(picked))).toContain('"template_id": "tpl_ubuntu",\n\t"coding_agent": "codex",')
    expect(createPythonParts(picked).find((part) => part.text === '"codex"')?.field).toBe('agent')
    expect(lineText(createPythonParts(request()))).not.toContain('coding_agent')
  })

  it('is a flag of the evs command, right after the image, and the line says everything', () => {
    const picked = request({ codingAgent: 'codex' })
    expect(lineText(createCliParts(picked, context))).toContain('--template ubuntu --coding-agent codex --cpu')
    expect(createCliParts(picked, context).find((part) => part.text === 'codex')?.field).toBe('agent')
    expect(lineText(createCliParts(request(), context))).not.toContain('--coding-agent')
    expect(lineGaps(picked)).toEqual([])
    expect(lineNote(picked, 'cli')).toBe('')
  })

  it('reads the memory an agent needs as a number or a string, and nothing when it does not say', () => {
    expect(agentMemoryMb(agents[0])).toBe(1024)
    expect(agentMemoryMb(agents[1])).toBe(2048)
    expect(agentMemoryMb({ recommendedMemoryMb: 'lots' })).toBe(0)
    expect(agentMemoryMb({})).toBe(0)
    expect(agentMemoryMb(undefined)).toBe(0)
  })

  it('warns when the agent needs more memory than the size has, and only then', () => {
    expect(agentMemoryWarning(agents[0], 512)).toBe('Claude Code needs about 1\u00a0GB of memory; this size has 512\u00a0MB.')
    expect(agentMemoryWarning(agents[1], 1024)).toBe('Codex needs about 2\u00a0GB of memory; this size has 1\u00a0GB.')
    expect(agentMemoryWarning(agents[0], 1024)).toBe('')
    expect(agentMemoryWarning({ id: 'pi', name: 'Pi' }, 512)).toBe('')
    expect(agentMemoryWarning(undefined, 512)).toBe('')
  })
})
