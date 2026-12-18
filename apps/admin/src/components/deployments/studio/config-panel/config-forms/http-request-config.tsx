import { requestIssues } from '../../utils/request-auth'
import type { RequestAuthentication, HttpRequestConfig, PaginationConfig, WebhookConfig } from '../../types'
import { Choice, Fields, hint, MappedText, NumberField, Toggle } from '../fields'

type Request = HttpRequestConfig | WebhookConfig
interface Props<T extends Request> {
    config: T
    onChange: (config: T) => void
}

function Pagination({ value, onChange }: { value?: PaginationConfig; onChange: (v?: PaginationConfig) => void }) {
    return <div className="space-y-3">
        <Choice label="Pagination" value={value?.mode ?? 'none'} onChange={(mode) => {
            if (mode === 'none') return onChange(undefined)
            onChange({ mode: mode as PaginationConfig['mode'], parameter: mode, startPage: 1, itemsPath: value?.itemsPath ?? 'items',
                cursorPath: 'next_cursor', maxPages: value?.maxPages ?? 5 })
        }}>
            <option value="none">Single request</option>
            <option value="page">Increment a page number</option>
            <option value="cursor">Follow a cursor</option>
        </Choice>
        {value && <>
            <div className="grid grid-cols-2 gap-2">
                <MappedText label="Query parameter" plain value={value.parameter} onChange={(parameter) => onChange({ ...value, parameter })} />
                <NumberField label="Page limit" min={1} max={20} value={value.maxPages} onChange={(maxPages) => onChange({ ...value, maxPages })} />
            </div>
            <MappedText label="Items path" plain placeholder="Leave blank for a root array" value={value.itemsPath} onChange={(itemsPath) => onChange({ ...value, itemsPath })} />
            {value.mode === 'cursor'
                ? <MappedText label="Next cursor path" plain placeholder="meta.next" value={value.cursorPath} onChange={(cursorPath) => onChange({ ...value, cursorPath })} />
                : <NumberField label="First page" min={0} max={1000000} value={value.startPage} onChange={(startPage) => onChange({ ...value, startPage })} />}
            <p className={hint}>Read up to 1,000 records from <code>$prev.items</code>. Check <code>$prev.limited</code> for a page limit. The body holds the last page. HTTP errors stop pagination.</p>
        </>}
    </div>
}

function Authentication({ config, onChange }: { config: Request; onChange: (value?: RequestAuthentication) => void }) {
    const auth = config.authentication
    const issues = auth && requestIssues(config)
    return <div className="space-y-2">
        <Choice label="Authentication" value={auth?.type ?? 'none'} onChange={(type) => {
            if (type === 'none') return onChange()
            const metadataKey = auth?.metadataKey || (type === 'header' ? 'apiKey' : type === 'basic' ? 'credentials' : 'token')
            onChange({ type: type as RequestAuthentication['type'], metadataKey, ...(type === 'header' ? { header: 'X-API-Key' } : {}) })
        }}>
            <option value="none">None</option>
            <option value="bearer">Bearer token</option>
            <option value="basic">Basic auth</option>
            <option value="header">API key in header</option>
        </Choice>
        {auth && <>
            {auth.type === 'header' && <MappedText plain label="Authentication header" value={auth.header ?? ''} onChange={(header) => onChange({ ...auth, header })} />}
            <MappedText plain label="Metadata key" value={auth.metadataKey} onChange={(metadataKey) => onChange({ ...auth, metadataKey })} />
            <p className={hint}>Only the key name is saved. In Test, open Headers and auth and set <code>{auth.metadataKey || 'this key'}</code> to {auth.type === 'basic' ? <code>user:password</code> : auth.type === 'bearer' ? 'the token without its prefix' : 'the API key'}. Callers supply it in request metadata.</p>
            {issues?.map((problem) => <p key={problem} role="alert" className="text-xs text-danger">{problem}</p>)}
        </>}
    </div>
}

export function RequestFields<T extends Request>({ config, onChange, webhook = false, tool = false }: Props<T> & { webhook?: boolean; tool?: boolean }) {
    const method = config.method || (webhook ? 'POST' : 'GET')
    const canRetry = webhook || method === 'GET' || method === 'HEAD'
    const http = !webhook ? config as HttpRequestConfig : undefined
    const raw = webhook ? (config as WebhookConfig).bodyTemplate : http?.body
    const body = config.bodyMode ?? 'raw'
    return <div className="space-y-4">
        <Choice label="Method" value={method} onChange={(method) => {
            const next = { ...config, method }
            if (!webhook && method !== 'GET') delete (next as HttpRequestConfig).pagination
            if (!webhook && !['GET', 'HEAD'].includes(method)) next.retries = 0
            if (tool && !['GET', 'HEAD'].includes(method) && body === 'raw') next.bodyMode = 'json'
            onChange(next)
        }}>
            {['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'].map((v) => <option key={v}>{v}</option>)}
        </Choice>
        <MappedText label="URL" value={config.url ?? ''} onChange={(url) => onChange({ ...config, url })} rows={2} placeholder="https://api.example.com/orders" />
        <Authentication config={config} onChange={(authentication) => {
            const next = { ...config }
            if (authentication) next.authentication = authentication
            else delete next.authentication
            onChange(next)
        }} />
        <Fields label="Query parameters" value={config.query ?? {}} onChange={(query) => onChange({ ...config, query })} />
        <div className="space-y-1.5">
            <Fields label="Headers" value={config.headers ?? {}} onChange={(headers) => onChange({ ...config, headers })} />
            <p className={hint}>The workflow saves these fields. Map a request header such as <code>{'{{$meta.token}}'}</code> to keep credentials out of the definition.</p>
        </div>
        {(!['GET', 'HEAD'].includes(method) || raw || body !== 'raw') && <div className="space-y-2">
            <Choice label="Body format" value={body} onChange={(bodyMode) => onChange({ ...config, bodyMode })}>
                {!tool && <option value="raw">Raw template</option>}
                <option value="json">JSON fields</option>
                <option value="form">URL encoded form</option>
            </Choice>
            {body === 'raw'
                ? <MappedText label="Body" rows={4} value={raw ?? ''} onChange={(value) => onChange({ ...config, [webhook ? 'bodyTemplate' : 'body']: value })} />
                : <Fields label="Body fields" value={config.jsonBody ?? {}} onChange={(jsonBody) => onChange({ ...config, jsonBody })} />}
        </div>}
        {http && method === 'GET' && <Pagination value={http.pagination} onChange={(pagination) => onChange({ ...config, pagination })} />}
        <div className="grid grid-cols-2 gap-2">
            <NumberField label="Timeout (ms)" value={config.timeoutMs ?? (webhook ? 10000 : 30000)} min={1} max={300000} onChange={(timeoutMs) => onChange({ ...config, timeoutMs })} />
            {canRetry && <NumberField label="Retries" min={0} max={3} value={config.retries ?? (webhook ? 3 : 0)} onChange={(retries) => onChange({ ...config, retries })} />}
        </div>
        {webhook && (config.retries ?? 3) > 0 && <p className={hint}>Retries can send a webhook more than once. Add an idempotency key if the receiver supports it.</p>}
        {!http?.pagination && <Toggle label={webhook ? 'Also fail on 4xx' : 'Fail on 4xx and 5xx'} checked={!!config.failOnError} onChange={(failOnError) => onChange({ ...config, failOnError })} />}
        {http && <MappedText label="Response variable" plain value={http.responseVariable ?? ''} placeholder="response" onChange={(responseVariable) => onChange({ ...config, responseVariable })} />}
        <p className={hint}>Use <code>$prev.status_code</code> and <code>$prev.body</code> in the next step. For a JSON response, add the field name to the body path.</p>
    </div>
}

export function HttpRequestConfigForm(props: Props<HttpRequestConfig>) {
    return <RequestFields {...props} />
}
