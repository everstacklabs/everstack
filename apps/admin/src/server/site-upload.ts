import { create } from '@everstack/client'
import {
  PublishSiteRequestSchema,
  FinalizeSiteRequestSchema,
  SiteAccess,
} from '@everstack/proto/everstack/hosting/v1/hosting_pb'
import { getSitesClient } from './sites'

export type Asset = { file: File; path: string }
export type UploadOptions = {
  slug: string
  spa: boolean
  noindex: boolean
  createOnly: boolean
}
export type UploadResult = { url: string; version: number; slug: string }

export function inventory(files: File[]): Asset[] {
  const paths = new Set<string>()
  const assets: Asset[] = []
  let bytes = 0
  for (const file of files) {
    const path =
      file.webkitRelativePath?.split('/').slice(1).join('/') || file.name
    if (/(^|\/)(\.DS_Store|\.nojekyll)$/.test(path)) continue
    if (
      /(^|\/)(\.gitignore|\.evsignore|\.git|\.everstack|node_modules|\.ssh|\.aws)(\/|$)|(^|\/)(\.env(\..*)?|\.npmrc|\.netrc|\.pypirc|\.git-credentials|\.htpasswd|credentials(\.json)?|id_(rsa|dsa|ecdsa|ed25519))$|\.(key|pem|p12|pfx)$/i.test(
        path,
      )
    )
      throw new Error(
        'This folder contains private or source files. Choose the built output folder only.',
      )
    if (
      path.includes('\\') ||
      path.split('/').some((p) => !p || p === '.' || p === '..') ||
      path.trim() !== path ||
      paths.has(path)
    )
      throw new Error('The folder includes a duplicate or invalid path.')
    if (!file.size || file.size > 100 * 1024 ** 2)
      throw new Error(path + ' must be nonempty and at most 100 MiB.')
    bytes += file.size
    if (bytes > 250 * 1024 ** 2 || paths.size >= 2000)
      throw new Error('Select at most 2,000 files totaling up to 250 MiB.')
    paths.add(path)
    assets.push({ file, path })
  }
  if (!paths.has('index.html'))
    throw new Error('Choose a folder with index.html at the top level.')
  return assets
}

export async function uploadSite(
  assets: Asset[],
  options: UploadOptions,
  progress: (text: string) => void,
  signal: AbortSignal,
): Promise<UploadResult> {
  const files = []
  progress('Checking files…')
  for (const { file, path } of assets) {
    signal.throwIfAborted()
    const digest = await crypto.subtle.digest(
      'SHA-256',
      await file.arrayBuffer(),
    )
    const sha256 = Array.from(new Uint8Array(digest), (b) =>
      b.toString(16).padStart(2, '0'),
    ).join('')
    files.push({
      path,
      sizeBytes: BigInt(file.size),
      sha256,
      contentType: file.type || '',
    })
  }
  const sitesClient = getSitesClient()
  const { slug, version, uploads, finalizeToken } =
    await sitesClient.publishSite(
      create(PublishSiteRequestSchema, {
        slug: options.slug,
        createOnly: options.createOnly,
        files,
        spaFallback: options.spa,
        access: options.noindex ? SiteAccess.NOINDEX : SiteAccess.PUBLIC,
      }),
      { signal },
    )
  const remaining = new Map(assets.map((a) => [a.path, a.file]))
  const plan = uploads.map((slot) => {
    const file = remaining.get(slot.path)
    const target = new URL(slot.uploadUrl)
    if (
      !file ||
      target.username ||
      target.password ||
      (target.protocol !== 'https:' &&
        !(
          target.protocol === 'http:' &&
          ['localhost', '127.0.0.1'].includes(target.hostname)
        ))
    )
      throw new Error(
        'The upload destinations are invalid. No files were sent.',
      )
    remaining.delete(slot.path)
    const headers = new Headers(slot.headers)
    // Browsers derive both from the request URL and the File body.
    headers.delete('host')
    headers.delete('content-length')
    return { target, headers, file }
  })
  if (remaining.size || !plan.length || !finalizeToken)
    throw new Error('The upload plan is incomplete. Try again.')
  let completed = 0
  const cancel = new AbortController()
  const uploadSignal = AbortSignal.any([signal, cancel.signal])
  async function worker() {
    for (let item = plan.pop(); item; item = plan.pop()) {
      uploadSignal.throwIfAborted()
      const res = await fetch(item.target, {
        method: 'PUT',
        headers: item.headers,
        body: item.file,
        credentials: 'omit',
        redirect: 'error',
        referrerPolicy: 'no-referrer',
        signal: uploadSignal,
      })
      if (!res.ok)
        throw new Error(
          'Upload failed (HTTP ' + res.status + '). Start a new deployment.',
        )
      progress('Uploaded ' + ++completed + ' of ' + files.length + ' files')
    }
  }
  try {
    await Promise.all(Array.from({ length: Math.min(6, plan.length) }, worker))
  } finally {
    cancel.abort()
  }
  signal.throwIfAborted()
  progress('Verifying deployment…')
  const result = await sitesClient.finalizeSite(
    create(FinalizeSiteRequestSchema, { slug, version, finalizeToken }),
    { signal },
  )
  return { url: result.url, slug: result.slug, version: result.version }
}
