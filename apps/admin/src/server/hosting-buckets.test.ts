import { createHash } from 'node:crypto'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import {
  createBucket, deleteBucket, deleteBucketFile, downloadBucketFile, listBucketFiles, maxFileBytes,
  readBucket, uploadBucketFile, validFileKey, type BucketScope,
} from './hosting-buckets'
import { bucketAccess, projectCapabilities } from './hosting-policy'
import { listProjectServices, readProduction } from './hosting-projects'

const base = 'https://gateway.example.test'
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))
const uuid = (i: number) => '12345678-1234-4234-8234-' + String(i).padStart(12, '0')
const project = { name: 'Shop', slug: 'shop', id: uuid(1), production_id: uuid(2), revision: 5 }
const usage = { bytes: 3, objects: 1, reserved_bytes: 0, reserved_objects: 0,
  pending_removal_bytes: 0, pending_removal_objects: 0, observed_at: '2026-12-16T12:34:56.123456Z' }
const item = { id: uuid(3), kind: 'bucket', placement: 'placed', bucket_id: uuid(4), placement_id: uuid(5),
  name: 'Photos', slug: 'photos', state: 'ready', usage } as const
const scope: BucketScope = { item, project }
const detail = { ...item, component_id: item.id, links: [], limits: {
  file_bytes: maxFileBytes, bucket_objects: 5000, instance_bytes: 1073741824, instance_objects: 10000,
} }
const path = base + '/v1/hosting/projects/' + project.id + '/environments/' + project.production_id + '/buckets'
const bucket = path + '/' + item.bucket_id
const signal = new AbortController().signal
const bytes = new Uint8Array([0, 0xff, 7])
const key = '写真/été #1.jpg'
const encoded = Buffer.from(key).toString('base64url')
const entry = { id: uuid(6), key, size_bytes: bytes.length, changed_at: usage.observed_at,
  sha256: createHash('sha256').update(bytes).digest('hex') }
const upload = { requestId: uuid(7), key, body: new Blob([bytes], { type: 'image/jpeg' }) }
const fetcher = vi.fn()
const json = (value: unknown, status = 200) => fetcher.mockResolvedValueOnce(Response.json(value, { status }))
beforeEach(() => {
  setActiveOrgId('selected')
  vi.stubGlobal('fetch', fetcher)
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetcher.mockReset()
  setActiveOrgId(null)
})

it('opts in only for the expanded environment and every page of the directory', async () => {
  const environment = { project, id: project.production_id, slug: 'production', kind: 'production',
    components: [item], links: [], bucket_links: [], truncated: false }
  const service = { project_id: project.id, project_slug: project.slug, slug: item.slug, kind: 'bucket',
    name: item.name, target_id: item.bucket_id, component_id: item.id }
  json(environment)
  await expect(readProduction('shop', signal, true)).resolves.toMatchObject({ components: [item] })
  json({ services: [], next: 'more/+' })
  json({ services: [service] })
  expect(await listProjectServices(signal, true)).toEqual([service])
  json(environment)
  await expect(readProduction('shop', signal)).rejects.toThrow()
  json({ services: [service] })
  await expect(listProjectServices(signal)).rejects.toThrow()
  expect(fetcher.mock.calls.map(([url]) => url.slice(base.length))).toEqual([
    '/v1/hosting/projects/shop/environments/production?include=products',
    '/v1/hosting/projects?view=services&include=products', '/v1/hosting/projects?view=services&include=products&after=more%2F%2B',
    '/v1/hosting/projects/shop/environments/production', '/v1/hosting/projects?view=services',
  ])
  for (const components of [[item, item], [{ ...item, sandbox_id: uuid(8) }], [{ ...item, bucket_id: 'bad' }]]) {
    json({ ...environment, components })
    await expect(readProduction('shop', signal, true)).rejects.toThrow()
  }
})

it('requires explicit read, Production and independent file and bucket permissions', async () => {
  const flags = { enabled: true, hosting_redesign: true, buckets: true, can_change_production: true, can_write: true,
    can_write_buckets: true, can_delete_bucket_files: true, can_delete_buckets: true, can_delete: true }
  json(flags)
  const owner = bucketAccess(await projectCapabilities(signal))
  expect(owner).toMatchObject({ read: true, write: true, deleteFiles: true, remove: true })
  for (const change of [{ buckets: 'true' }, { buckets: undefined }, { enabled: false }, { hosting_redesign: false }]) {
    json({ ...flags, ...change })
    expect(bucketAccess(await projectCapabilities(signal))).toEqual({ read: false, write: false, deleteFiles: false, remove: false })
  }
  for (const change of [{ can_change_production: false }, { can_write_buckets: 1, can_delete_bucket_files: 'yes', can_delete: false }]) {
    json({ ...flags, ...change })
    const reader = bucketAccess(await projectCapabilities(signal))
    expect(reader).toMatchObject({ read: true, write: false, deleteFiles: false, remove: false })
    expect(reader.mode).not.toBe(owner.mode)
  }
})

it('pins creation and deletion to the same Production revision, name and scoped IDs', async () => {
  const intent = { request_id: uuid(7), name: item.name, slug: item.slug }
  json({ kind: 'bucket', bucket_id: item.bucket_id, component_id: item.id, placement_id: item.placement_id,
    revision: 6, usage: { bytes: 0, objects: 0, reserved_bytes: 0 } }, 201)
  expect((await createBucket(project, intent, signal)).component_id).toBe(item.id)
  json({ ...detail, private_data: 'omit' })
  expect(await readBucket(scope, signal)).not.toHaveProperty('private_data')
  await expect(deleteBucket(scope, 'photos', signal)).rejects.toMatchObject({ code: 'invalid' })
  json({ state: 'closing' }, 202)
  expect(await deleteBucket(scope, item.name, signal)).toEqual({ state: 'closing' })
  json({ ...project, revision: 6 })
  expect(await deleteBucket(scope, item.name, signal)).toEqual({ state: 'deleted' })
  expect(fetcher.mock.calls.map(([url, init]) => [url, init.method, init.body && JSON.parse(init.body)])).toEqual([
    [path, 'POST', { ...intent, revision: 5 }], [bucket, 'GET', undefined],
    [bucket, 'DELETE', { revision: 5, confirm: item.name }], [bucket, 'DELETE', { revision: 5, confirm: item.name }],
  ])
  for (const [, init] of fetcher.mock.calls) {
    expect(init).toMatchObject({ credentials: 'include', cache: 'no-store', redirect: 'error', signal: expect.any(AbortSignal),
      headers: { 'x-org-id': 'selected', ...(init.body && { 'Content-Type': 'application/json' }) } })
  }
})

it('rejects a response for a different placement, invalid counters and malformed path segments', async () => {
  for (const patch of [{ bucket_id: uuid(8) }, { placement_id: uuid(8) }, { component_id: uuid(8) }, { name: 'Different' },
    { links: [{}] }, { usage: { ...usage, bytes: -1 } }, { usage: { ...usage, reserved_objects: undefined } }]) {
    json({ ...detail, ...patch })
    await expect(readBucket(scope, signal)).rejects.toThrow()
  }
  fetcher.mockClear()
  for (const value of ['../another', uuid(9) + '?id=x', uuid(9).replace('1', 'A'), '00000000-0000-0000-0000-000000000000']) {
    await expect(readBucket({ ...scope, project: { ...project, id: value } }, signal)).rejects.toThrow()
    await expect(deleteBucketFile(scope, value, signal)).rejects.toThrow()
    await expect(listBucketFiles(scope, '', value, signal)).rejects.toThrow()
  }
  expect(fetcher).not.toHaveBeenCalled()
})

it('sends real binary Blobs and unpadded UTF-8 keys and keeps the exact request on replay', async () => {
  json({ id: entry.id, state: 'verifying' }, 202)
  json(entry, 201)
  json(entry)
  for (const state of ['verifying', 'ready', 'ready']) {
    expect(await uploadBucketFile(scope, upload, signal)).toEqual({ state, id: entry.id })
  }
  for (const [url, init] of fetcher.mock.calls) {
    expect(url).toBe(bucket + '/files')
    expect(init.method).toBe('PUT')
    expect(init.body).toBe(upload.body)
    expect(init.headers).toEqual({ 'x-org-id': 'selected', 'Content-Type': 'application/octet-stream',
      'X-Content-SHA256': entry.sha256, 'Idempotency-Key': upload.requestId, 'X-Bucket-Key': encoded })
  }
  json({ ...entry, size_bytes: 0, sha256: createHash('sha256').digest('hex') }, 201)
  expect(await uploadBucketFile(scope, { ...upload, body: new Blob() }, signal)).toMatchObject({ state: 'ready' })
  json({ ...entry, key: 'different' })
  await expect(uploadBucketFile(scope, upload, signal)).rejects.toThrow()
})

it('validates bytes and segments before transfer and respects cancellation during hashing', async () => {
  for (const name of ['a', '📷'.repeat(128), 'photos/50% off/summer #1', '%zz']) expect(validFileKey(name)).toBe(true)
  for (const name of ['', 'x//y', '/', '/x', '../x', 'x/./y', 'x/..', 'x/', 'x\\y', 'a%2Fb', '%252f', 'x%41',
    'x\n', '\u0080', '\ud800', '📷'.repeat(128) + 'x']) {
    await expect(uploadBucketFile(scope, { ...upload, key: name }, signal)).rejects.toThrow()
  }
  const controller = new AbortController()
  const request = uploadBucketFile(scope, upload, controller.signal)
  controller.abort()
  await expect(request).rejects.toThrow()
  expect(fetcher).not.toHaveBeenCalled()
})

it('uses the exact key header on each page and rejects an unrelated result or looping cursor', async () => {
  json({ files: [entry], next: entry.id })
  json({ files: [] })
  const first = await listBucketFiles(scope, key, undefined, signal)
  expect(first.files).toEqual([entry])
  expect(await listBucketFiles(scope, key, first.next, signal)).toEqual({ files: [] })
  expect(fetcher.mock.calls.map(([url, init]) => [url, init.headers['X-Bucket-Key']])).toEqual([
    [bucket + '/files?limit=50', encoded], [bucket + '/files?limit=50&after=' + entry.id, encoded],
  ])
  json({ files: [entry] })
  await expect(listBucketFiles(scope, 'other', undefined, signal)).rejects.toThrow()
  json({ files: [entry], next: entry.id })
  await expect(listBucketFiles(scope, '', entry.id, signal)).rejects.toThrow()
})

it('verifies binary downloads and refuses truncation, changed bytes and non-file responses', async () => {
  const response = (data: Uint8Array<ArrayBuffer>, type = 'application/octet-stream') =>
    fetcher.mockResolvedValueOnce(new Response(data, { headers: { 'Content-Type': type } }))
  response(bytes)
  const result = await downloadBucketFile(scope, entry, signal)
  expect(result).toBeInstanceOf(Blob)
  expect(new Uint8Array(await result.arrayBuffer())).toEqual(bytes)
  expect(fetcher.mock.calls[0][0]).toBe(bucket + '/files/' + entry.id)
  response(bytes.slice(1))
  response(new Uint8Array([0, 0, 0]))
  response(bytes, 'text/html')
  for (let i = 0; i < 3; i++) await expect(downloadBucketFile(scope, entry, signal)).rejects.toThrow()
})

it('confirms only the immutable object ID and distinguishes pending removal from completion', async () => {
  json({ id: uuid(8), state: 'deleting' }, 202)
  await expect(deleteBucketFile(scope, entry.id, signal)).rejects.toThrow()
  json({ id: entry.id, state: 'deleting' }, 202)
  expect(await deleteBucketFile(scope, entry.id, signal)).toMatchObject({ state: 'deleting' })
  fetcher.mockResolvedValueOnce(new Response(null, { status: 204 }))
  expect(await deleteBucketFile(scope, entry.id, signal)).toMatchObject({ state: 'deleted' })
  for (const [url, init] of fetcher.mock.calls) {
    expect(url).toBe(bucket + '/files/' + entry.id)
    expect(JSON.parse(init.body)).toEqual({ confirm: entry.id })
  }
})

it.each([[401, 'forbidden'], [403, 'forbidden'], [404, 'not_found'], [413, 'too_large'], [415, 'unsupported_media_type'],
  [422, 'checksum'], [429, 'throttled'], [503, 'unavailable'], [500, 'unknown']] as const)(
  'uses HTTP %i without exposing an upstream message', async (status, code) => {
    fetcher.mockResolvedValueOnce(new Response('provider details', { status }))
    await expect(readBucket(scope, signal)).rejects.toMatchObject({ code, message: expect.not.stringContaining('provider') })
  })
it.each(['conflict', 'request_used', 'changed', 'not_empty', 'pending', 'quota', 'busy', 'unknown'])(
  'recognizes the safe conflict code %s', async (code) => {
    json({ code, error: 'provider details' }, 409)
    await expect(readBucket(scope, signal)).rejects.toMatchObject({ code, message: expect.not.stringContaining('provider') })
  })
