import { z } from 'zod'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest } from './hosting-policy'
import { bucketId, bucketUsage, projectSchema, ProjectError, type BucketComponent, type Project } from './hosting-projects'

export const maxFileBytes = 16 * 1024 * 1024
const positive = z.number().int().positive().safe()
const detail = z.object({
  bucket_id: bucketId, component_id: bucketId, placement_id: bucketId,
  slug: z.string(), name: z.string(), state: z.enum(['ready', 'closing']), usage: bucketUsage,
  limits: z.object({ file_bytes: positive.max(maxFileBytes), bucket_objects: positive, instance_bytes: positive, instance_objects: positive }),
  links: z.array(z.never()).max(0),
})
const created = z.object({
  bucket_id: bucketId, component_id: bucketId, placement_id: bucketId, kind: z.literal('bucket'),
  revision: positive, usage: z.object({ bytes: z.literal(0), objects: z.literal(0), reserved_bytes: z.literal(0) }),
})
const file = z.object({
  id: bucketId, key: z.string().refine(validFileKey), size_bytes: z.number().int().nonnegative().max(maxFileBytes),
  sha256: z.string().regex(/^[a-f0-9]{64}$/), changed_at: z.string().datetime({ offset: true }),
})
const page = z.object({ files: z.array(file).max(50), next: bucketId.optional() })

export type Bucket = z.infer<typeof detail>
export type BucketFile = z.infer<typeof file>
export type BucketScope = { project: Project; item: BucketComponent }
export type BucketCreate = { request_id: string; slug: string; name: string }
export type Upload = { requestId: string; key: string; body: Blob }

// Never display provider or proxy responses, including on a successful status
// with an unexpected body. A timed-out write may already have been committed.
const messages = {
  invalid: 'Check the name and try again.',
  forbidden: 'Your access changed. Check your permissions before continuing.',
  not_found: 'This item is no longer available. Refresh to check what changed.',
  conflict: 'That name or request is already in use. Nothing was overwritten.',
  request_used: 'This request was already used. Check the project before creating another bucket.',
  changed: 'This project changed. Reload it and review your changes.',
  not_empty: 'Remove every file before deleting this bucket.',
  pending: 'A file operation is still in progress. Check again when it finishes.',
  quota: 'Storage limit reached. Free up space or check your plan.',
  busy: 'File storage is busy. Try again in a moment.',
  too_large: 'This file exceeds the upload limit.',
  unsupported_media_type: 'This file could not be uploaded in the required format.',
  checksum: 'The file didn’t pass its integrity check. Try again.',
  throttled: 'Too many requests. Try again in a moment.',
  unavailable: 'File storage is temporarily unavailable. Try again.',
  unknown: 'Couldn’t confirm the result. Check file storage or retry the same request.',
}
type Code = keyof typeof messages

// A used request id on upload. The draft gets a new id, since retrying the
// same one can only repeat this answer. Existing files are never replaced.
export const uploadRequestUsed = 'This upload request was already used. Check the file list, then upload again.'

export class BucketError extends ProjectError {
  constructor(readonly code: Code) {
    super(messages[code], code === 'forbidden' ? 'denied' : code === 'not_found' ? 'missing'
      : code === 'changed' || code === 'request_used' ? 'changed' : code === 'conflict' ? 'conflict' : 'unknown')
  }
}

const byStatus: Record<number, Code> = {
  400: 'invalid', 401: 'forbidden', 403: 'forbidden', 404: 'not_found', 413: 'too_large',
  415: 'unsupported_media_type', 422: 'checksum', 429: 'throttled', 503: 'unavailable',
}
const conflict = z.object({ code: z.enum(['conflict', 'request_used', 'changed', 'not_empty', 'pending', 'quota', 'busy']) })

function id(value: string) {
  if (!bucketId.safeParse(value).success) throw new BucketError('invalid')
  return value
}

function collection(p: Project) {
  return '/v1/hosting/projects/' + id(p.id) + '/environments/' + id(p.production_id) + '/buckets'
}

function bucketPath({ project, item }: BucketScope) {
  return collection(project) + '/' + id(item.bucket_id)
}

function json(value: object) {
  return { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) }
}

async function send(signal: AbortSignal, path: string, method = 'GET',
  input?: { headers: Record<string, string>; body?: string | Blob }) {
  signal.throwIfAborted()
  const transfer = method === 'PUT' || path.includes('/files/')
  const options = hostingRequest(signal, transfer ? 65_000 : 15_000)
  const response = await fetch(getApiBaseUrl() + path, {
    ...options, method, headers: { ...options.headers, ...input?.headers }, body: input?.body,
  })
  options.signal.throwIfAborted()
  if (!response.ok) {
    if (response.status === 409) {
      const result = conflict.safeParse(await response.json().catch(() => null))
      throw new BucketError(result.data?.code ?? 'unknown')
    }
    throw new BucketError(byStatus[response.status] ?? 'unknown')
  }
  return {
    response, signal: options.signal,
    async parse<T>(schema: z.ZodType<T>, status = 200) {
      if (response.status !== status) throw new BucketError('unknown')
      const data = schema.safeParse(await response.json().catch(() => null))
      options.signal.throwIfAborted()
      if (!data.success) throw new BucketError('unknown')
      return data.data
    },
  }
}

export async function createBucket(project: Project, input: BucketCreate, signal: AbortSignal) {
  const result = await send(signal, collection(project), 'POST', json({
    request_id: id(input.request_id), revision: project.revision, slug: input.slug, name: input.name,
  }))
  const bucket = await result.parse(created, 201)
  if (bucket.revision !== project.revision + 1) throw new BucketError('unknown')
  return bucket
}

export async function readBucket(scope: BucketScope, signal: AbortSignal) {
  const result = await send(signal, bucketPath(scope))
  const bucket = await result.parse(detail)
  const { item } = scope
  if (bucket.bucket_id !== item.bucket_id || bucket.component_id !== item.id || bucket.placement_id !== item.placement_id ||
    bucket.slug !== item.slug || bucket.name !== item.name) throw new BucketError('not_found')
  return bucket
}

export async function deleteBucket(scope: BucketScope, confirm: string, signal: AbortSignal) {
  if (confirm !== scope.item.name) throw new BucketError('invalid')
  const result = await send(signal, bucketPath(scope), 'DELETE', json({ revision: scope.project.revision, confirm }))
  if (result.response.status === 202) return result.parse(z.object({ state: z.literal('closing') }), 202)
  const project = await result.parse(projectSchema)
  if (project.id !== scope.project.id || project.production_id !== scope.project.production_id ||
    project.revision !== scope.project.revision + 1) throw new BucketError('unknown')
  return { state: 'deleted' } as const
}

export function validFileKey(key: string) {
  return !!key && key.length <= 512 && new TextEncoder().encode(key).length <= 512 &&
    !/[\\\p{Cc}\p{Cs}]|%[\da-f]{2}/iu.test(key) && key.split('/').every((part) => part && part !== '.' && part !== '..')
}

function encodedKey(key: string) {
  if (!validFileKey(key)) throw new BucketError('invalid')
  return btoa(String.fromCharCode(...new TextEncoder().encode(key))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export async function listBucketFiles(scope: BucketScope, key: string, after: string | undefined, signal: AbortSignal) {
  const path = bucketPath(scope) + '/files?limit=50' + (after ? '&after=' + id(after) : '')
  const result = await send(signal, path, 'GET', key ? { headers: { 'X-Bucket-Key': encodedKey(key) } } : undefined)
  const listing = await result.parse(page)
  const { files, next } = listing
  if (files.some((entry) => (key && entry.key !== key) || entry.id === after) ||
    new Set(files.map((entry) => entry.id)).size !== files.length ||
    (next && next !== files.at(-1)?.id)) throw new BucketError('unknown')
  return listing
}

async function sha256(body: Blob) {
  const digest = await crypto.subtle.digest('SHA-256', await body.arrayBuffer())
  return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

export async function uploadBucketFile(scope: BucketScope, upload: Upload, signal: AbortSignal, onSending?: () => void) {
  const { body, key, requestId } = upload
  if (body.size > maxFileBytes) throw new BucketError('too_large')
  const header = encodedKey(key)
  signal.throwIfAborted()
  const digest = await sha256(body)
  signal.throwIfAborted()
  onSending?.()
  // Send the original immutable Blob. The browser supplies Content-Length.
  const result = await send(signal, bucketPath(scope) + '/files', 'PUT', {
    headers: { 'Content-Type': 'application/octet-stream', 'X-Bucket-Key': header,
      'X-Content-SHA256': digest, 'Idempotency-Key': id(requestId) },
    body,
  })
  if (result.response.status === 202) return result.parse(z.object({ id: bucketId, state: z.literal('verifying') }), 202)
  const saved = await result.parse(file, result.response.status === 201 ? 201 : 200)
  if (saved.key !== key || saved.size_bytes !== body.size || saved.sha256 !== digest) throw new BucketError('unknown')
  return { id: saved.id, state: 'ready' } as const
}

export async function downloadBucketFile(scope: BucketScope, entry: BucketFile, signal: AbortSignal) {
  const result = await send(signal, bucketPath(scope) + '/files/' + id(entry.id))
  const { response } = result
  if (response.status !== 200 || response.headers.get('Content-Type') !== 'application/octet-stream') {
    throw new BucketError('unknown')
  }
  const body = await response.blob()
  if (body.size !== entry.size_bytes || await sha256(body) !== entry.sha256) throw new BucketError('checksum')
  result.signal.throwIfAborted()
  return body
}

export async function deleteBucketFile(scope: BucketScope, objectId: string, signal: AbortSignal) {
  const result = await send(signal, bucketPath(scope) + '/files/' + id(objectId), 'DELETE', json({ confirm: objectId }))
  if (result.response.status === 204) return { id: objectId, state: 'deleted' } as const
  const pending = await result.parse(z.object({ id: bucketId, state: z.literal('deleting') }), 202)
  if (pending.id !== objectId) throw new BucketError('unknown')
  return pending
}
