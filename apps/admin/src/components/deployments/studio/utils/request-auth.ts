import type { StudioNode, RequestAuthentication } from '../types'

type RequestSettings = { url?: unknown; headers?: unknown; authentication?: unknown }
const validKey = /^[a-zA-Z0-9_.-]{1,128}$/
const reserved = /^(?:host|content-length|transfer-encoding|connection|proxy-authorization|proxy-connection|upgrade|te|trailer|keep-alive)$/i

export function requestIssues(settings: RequestSettings, tool = false) {
    const problems: string[] = []
    const auth = settings.authentication as RequestAuthentication | undefined
    if (!settings.url) problems.push('Enter a URL.')
    else if (tool || auth) {
        try {
            const raw = String(settings.url)
            const url = new URL(raw)
            if (url.username || url.password || !/^https?:$/.test(url.protocol) || /[{}]/.test(url.host) || !/^https?:\/\//i.test(raw)) throw new Error()
            if (auth && url.protocol !== 'https:') problems.push('Request authentication requires HTTPS.')
        } catch { problems.push('Use a fixed HTTP or HTTPS origin without credentials.') }
    }
    if (auth) {
        if (!['basic', 'bearer', 'header'].includes(auth.type)) problems.push('Choose an authentication method.')
        if (!validKey.test(auth.metadataKey ?? '')) problems.push('Enter a metadata key. Use letters, digits, underscores, dots or hyphens.')
        const header = auth.type === 'header' ? auth.header : 'Authorization'
        if (!header || !validKey.test(header) || reserved.test(header)) problems.push('Enter a valid authentication header name.')
        else if (Object.keys(settings.headers ?? {}).some((k) => k.toLowerCase() === header.toLowerCase())) problems.push('Remove the duplicate ' + header + ' header.')
    }
    return problems
}

export function credentialKeys(nodes: StudioNode[]) {
    const keys = new Set<string>()
    for (const { data } of nodes) {
        const config = data.config
        if (data.nodeType === 'auth' && 'mode' in config && config.mode !== 'none') {
            keys.add('headerName' in config && typeof config.headerName === 'string' && config.headerName || 'Authorization')
        }
        const request = data.nodeType === 'agentTool' && 'settings' in config && 'kind' in config && config.kind === 'httpRequest'
            ? config.settings : data.nodeType === 'httpRequest' || data.nodeType === 'webhook' ? config : undefined
        const auth = (request as RequestSettings | undefined)?.authentication as RequestAuthentication | undefined
        if (auth?.metadataKey) keys.add(auth.metadataKey)
    }
    return [...keys]
}
