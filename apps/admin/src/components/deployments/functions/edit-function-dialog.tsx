import { useState, useEffect } from 'react'
import { ui } from '@everstack/ui'
import { ExecutionMode, type Function } from '@/server/functions'
import { useUpdateFunction, useFunctions, useIsolationStatus } from '@/hooks/deployments/use-functions'
import { toast } from '@everstack/ui/components'
import { JSONEditor } from './json-editor'
import { CodeEditor } from './code-editor'

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    Button,
    Input,
    Label,
    Select,
    SelectTrigger,
    SelectValue,
    SelectContent,
    SelectItem,
    Textarea,
    Switch,
} = ui

interface EditFunctionDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    functionData: Function | null
}

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']

export function EditFunctionDialog({ open, onOpenChange, functionData }: EditFunctionDialogProps) {
    // Basic info
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [enabled, setEnabled] = useState(true)

    // Mode (read-only in edit)
    const [mode, setMode] = useState<ExecutionMode>(ExecutionMode.WEBHOOK)

    // Webhook config
    const [webhookUrl, setWebhookUrl] = useState('')
    const [webhookMethod, setWebhookMethod] = useState('POST')
    const [webhookHeaders, setWebhookHeaders] = useState('')
    const [webhookTimeout, setWebhookTimeout] = useState('30000')

    // Proxy config
    const [proxyBaseUrl, setProxyBaseUrl] = useState('')
    const [proxyPath, setProxyPath] = useState('')
    const [proxyMethod, setProxyMethod] = useState('POST')

    // Isolated config
    const [runtime, setRuntime] = useState('nodejs20')
    const [packages, setPackages] = useState('')
    const [dockerHost, setDockerHost] = useState('')

    // Advanced settings
    const [timeoutMs, setTimeoutMs] = useState('30000')
    const [memoryMb, setMemoryMb] = useState('128')
    const [maxRetries, setMaxRetries] = useState('3')

    // Parameters (JSON Schema)
    const [parametersJson, setParametersJson] = useState('')

    const updateFunctionMutation = useUpdateFunction()
    const listFunctionsQuery = useFunctions()

    // Populate form when functionData changes
    useEffect(() => {
        if (functionData) {
            setName(functionData.name)
            setDescription(functionData.description || '')
            setEnabled(functionData.enabled)
            setMode(functionData.mode)
            setTimeoutMs(functionData.timeoutMs?.toString() || '30000')
            setMemoryMb(functionData.memoryMb?.toString() || '128')
            setMaxRetries(functionData.maxRetries?.toString() || '3')

            if (functionData.parameters) {
                setParametersJson(JSON.stringify(functionData.parameters, null, 2))
            } else {
                setParametersJson('')
            }

            if (functionData.webhook) {
                setWebhookUrl(functionData.webhook.url)
                setWebhookMethod(functionData.webhook.method)
                setWebhookHeaders(
                    Object.keys(functionData.webhook.headers).length > 0
                        ? JSON.stringify(functionData.webhook.headers, null, 2)
                        : ''
                )
                setWebhookTimeout(functionData.webhook.timeoutMs?.toString() || '30000')
            }

            if (functionData.proxy) {
                setProxyBaseUrl(functionData.proxy.baseUrl)
                setProxyPath(functionData.proxy.path)
                setProxyMethod(functionData.proxy.method)
            }

            if (functionData.isolated) {
                setRuntime(functionData.isolated.runtime || 'nodejs20')
                setCode(functionData.isolated.code || '')
                setPackages((functionData.isolated.packages ?? []).join('\n'))
                setDockerHost(functionData.isolated.dockerHost || '')
            }
        }
    }, [functionData])

    const parseHeaders = (headersStr: string): { [key: string]: string } => {
        if (!headersStr.trim()) return {}
        try {
            return JSON.parse(headersStr)
        } catch {
            const headers: { [key: string]: string } = {}
            headersStr.split('\n').forEach(line => {
                const colonIndex = line.indexOf(':')
                if (colonIndex > 0) {
                    const key = line.substring(0, colonIndex).trim()
                    const value = line.substring(colonIndex + 1).trim()
                    if (key) headers[key] = value
                }
            })
            return headers
        }
    }

    const parseParameters = (): object | undefined => {
        if (!parametersJson.trim()) return undefined
        try {
            return JSON.parse(parametersJson)
        } catch {
            return undefined
        }
    }

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()

        if (!functionData) return

        try {
            const params = parseParameters()

            await updateFunctionMutation.mutateAsync({
                id: functionData.id,
                name: name.trim(),
                description: description.trim() || undefined,
                enabled,
                parameters: params as any,
                webhook: mode === ExecutionMode.WEBHOOK ? {
                    url: webhookUrl.trim(),
                    method: webhookMethod,
                    headers: parseHeaders(webhookHeaders),
                    timeoutMs: parseInt(webhookTimeout) || 30000,
                } : undefined,
                proxy: mode === ExecutionMode.PROXY ? {
                    baseUrl: proxyBaseUrl.trim(),
                    path: proxyPath.trim(),
                    method: proxyMethod,
                } : undefined,
                isolated: mode === ExecutionMode.ISOLATED ? {
                    runtime,
                    code,
                    packages: packages.split(/[,\n]/).map(s => s.trim()).filter(Boolean),
                    dockerHost: dockerHost.trim() || undefined,
                } : undefined,
                timeoutMs: parseInt(timeoutMs) || undefined,
                memoryMb: parseInt(memoryMb) || undefined,
                maxRetries: parseInt(maxRetries) || undefined,
            })

            toast.success('Function updated successfully!')
            onOpenChange(false)
            listFunctionsQuery.refetch()
        } catch (error) {
            console.error('Failed to update function:', error)
            toast.error('Failed to update function')
        }
    }

    const handleClose = () => {
        onOpenChange(false)
    }

    const getModeLabel = (mode: ExecutionMode): string => {
        switch (mode) {
            case ExecutionMode.WEBHOOK:
                return 'Webhook'
            case ExecutionMode.PROXY:
                return 'Proxy'
            case ExecutionMode.ISOLATED:
                return 'Isolated'
            default:
                return 'Unknown'
        }
    }

    const isValid = name.trim().length > 0 && (
        (mode === ExecutionMode.WEBHOOK && webhookUrl.trim().length > 0) ||
        (mode === ExecutionMode.PROXY && proxyBaseUrl.trim().length > 0) ||
        (mode === ExecutionMode.ISOLATED && code.trim().length > 0)
    )

    if (!functionData) return null

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className='w-[650px] max-h-[90vh] overflow-y-auto scrollbar-macos'>
                <DialogTitle>Edit Function</DialogTitle>
                <DialogDescription className='text-white/70'>
                    Update the configuration for <strong className='text-white'>{functionData.name}</strong>
                </DialogDescription>

                <form onSubmit={handleSubmit} className='space-y-6 mt-4'>
                    {/* Basic Info Section */}
                    <div className='space-y-4'>
                        <h3 className='text-sm font-medium text-white/80 border-b border-brand-main-600 pb-2'>
                            Basic Information
                        </h3>

                        <div className='flex items-center justify-between'>
                            <div>
                                <Label>Enabled</Label>
                                <p className='text-xs text-white/50'>Function is active and can be invoked</p>
                            </div>
                            <Switch
                                checked={enabled}
                                onCheckedChange={setEnabled}
                            />
                        </div>

                        <div className='space-y-2'>
                            <Label htmlFor='name'>Name *</Label>
                            <Input
                                id='name'
                                value={name}
                                onChange={(e) => setName(e.target.value)}
                                required
                                className='bg-brand-main-900 border-brand-main-600'
                            />
                        </div>

                        <div className='space-y-2'>
                            <Label htmlFor='description'>Description</Label>
                            <Textarea
                                id='description'
                                value={description}
                                onChange={(e) => setDescription(e.target.value)}
                                className='bg-brand-main-900 border-brand-main-600 min-h-[80px]'
                            />
                        </div>

                        <div className='space-y-2'>
                            <Label>Mode</Label>
                            <div className='px-3 py-2 rounded border border-brand-main-600 bg-brand-main-800 text-white/70'>
                                {getModeLabel(mode)}
                            </div>
                            <p className='text-xs text-white/50'>Execution mode cannot be changed after creation</p>
                        </div>

                        {mode !== ExecutionMode.ISOLATED && (
                            <div className='space-y-2'>
                                <Label htmlFor='parameters'>Parameters (JSON Schema)</Label>
                                <JSONEditor
                                    value={parametersJson}
                                    onChange={setParametersJson}
                                    height='160px'
                                />
                            </div>
                        )}
                    </div>

                    {/* Mode-specific Config */}
                    <div className='space-y-4'>
                        <h3 className='text-sm font-medium text-white/80 border-b border-brand-main-600 pb-2'>
                            {mode === ExecutionMode.WEBHOOK ? 'Webhook Configuration' : mode === ExecutionMode.PROXY ? 'Proxy Configuration' : 'Isolated Configuration'}
                        </h3>

                        {mode === ExecutionMode.WEBHOOK && (
                            <>
                                <div className='space-y-2'>
                                    <Label htmlFor='webhookUrl'>URL *</Label>
                                    <Input
                                        id='webhookUrl'
                                        value={webhookUrl}
                                        onChange={(e) => setWebhookUrl(e.target.value)}
                                        required
                                        className='bg-brand-main-900 border-brand-main-600'
                                    />
                                </div>

                                <div className='grid grid-cols-2 gap-4'>
                                    <div className='space-y-2'>
                                        <Label htmlFor='webhookMethod'>Method</Label>
                                        <Select value={webhookMethod} onValueChange={setWebhookMethod}>
                                            <SelectTrigger className='bg-brand-main-800 border-brand-main-600 text-white'>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className='bg-brand-main-800 border-brand-main-600 text-white'>
                                                {HTTP_METHODS.map((method) => (
                                                    <SelectItem key={method} value={method}>
                                                        {method}
                                                    </SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='webhookTimeout'>Timeout (ms)</Label>
                                        <Input
                                            id='webhookTimeout'
                                            type='number'
                                            value={webhookTimeout}
                                            onChange={(e) => setWebhookTimeout(e.target.value)}
                                            className='bg-brand-main-900 border-brand-main-600'
                                        />
                                    </div>
                                </div>

                                <div className='space-y-2'>
                                    <Label htmlFor='webhookHeaders'>Headers (JSON)</Label>
                                    <JSONEditor
                                        value={webhookHeaders}
                                        onChange={setWebhookHeaders}
                                        height='100px'
                                    />
                                </div>
                            </>
                        )}

                        {mode === ExecutionMode.PROXY && (
                            <>
                                <div className='space-y-2'>
                                    <Label htmlFor='proxyBaseUrl'>Base URL *</Label>
                                    <Input
                                        id='proxyBaseUrl'
                                        value={proxyBaseUrl}
                                        onChange={(e) => setProxyBaseUrl(e.target.value)}
                                        required
                                        className='bg-brand-main-900 border-brand-main-600'
                                    />
                                </div>

                                <div className='grid grid-cols-2 gap-4'>
                                    <div className='space-y-2'>
                                        <Label htmlFor='proxyPath'>Path</Label>
                                        <Input
                                            id='proxyPath'
                                            value={proxyPath}
                                            onChange={(e) => setProxyPath(e.target.value)}
                                            className='bg-brand-main-900 border-brand-main-600'
                                        />
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='proxyMethod'>Method</Label>
                                        <Select value={proxyMethod} onValueChange={setProxyMethod}>
                                            <SelectTrigger className='bg-brand-main-800 border-brand-main-600 text-white'>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className='bg-brand-main-800 border-brand-main-600 text-white'>
                                                {HTTP_METHODS.map((method) => (
                                                    <SelectItem key={method} value={method}>
                                                        {method}
                                                    </SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                </div>
                            </>
                        )}

                        {mode === ExecutionMode.ISOLATED && (
                            <>
                                <div className='space-y-2'>
                                    <Label htmlFor='runtime'>Runtime *</Label>
                                    <Select
                                        value={runtime}
                                        onValueChange={setRuntime}
                                    >
                                        <SelectTrigger className='bg-brand-main-800 border-brand-main-600 text-white'>
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className='bg-brand-main-800 border-brand-main-600 text-white'>
                                            <SelectItem value='nodejs20'>Node.js 20</SelectItem>
                                            <SelectItem value='deno'>Deno (TypeScript)</SelectItem>
                                            <SelectItem value='python3'>Python 3</SelectItem>
                                        </SelectContent>
                                    </Select>
                                </div>

                                <div className='space-y-2'>
                                    <Label>Code *</Label>
                                    <CodeEditor
                                        value={code}
                                        onChange={setCode}
                                        language={runtime === 'deno' ? 'typescript' : runtime === 'python3' ? 'python' : 'javascript'}
                                        height='250px'
                                        placeholder={
                                            runtime === 'python3'
                                                ? 'async def handler(args: dict) -> dict:\n    return {"result": "hello"}'
                                                : runtime === 'deno'
                                                ? 'export default async function(args: Record<string, unknown>) {\n    return { result: "hello" };\n}'
                                                : 'export default async function(args) {\n    return { result: "hello" };\n}'
                                        }
                                    />
                                </div>

                                <div className='space-y-2'>
                                    <Label htmlFor='packages'>Packages</Label>
                                    <Textarea
                                        id='packages'
                                        placeholder={
                                            runtime === 'python3'
                                                ? 'requests\nnumpy\npandas'
                                                : runtime === 'deno'
                                                ? 'Deno uses URL imports — no packages needed'
                                                : 'axios\nlodash\nnode-fetch'
                                        }
                                        value={packages}
                                        onChange={(e) => setPackages(e.target.value)}
                                        className='bg-brand-main-900 border-brand-main-600 min-h-[80px] font-mono text-sm'
                                    />
                                    <p className='text-xs text-white/50'>
                                        {runtime === 'python3'
                                            ? 'Pip packages, one per line or comma-separated'
                                            : runtime === 'deno'
                                            ? 'Deno uses URL imports in code — no package list needed'
                                            : 'npm packages, one per line or comma-separated'}
                                    </p>
                                </div>

                                <div className='space-y-2'>
                                    <Label htmlFor='dockerHost'>Docker Host</Label>
                                    <Input
                                        id='dockerHost'
                                        placeholder='Leave empty for default (local Docker)'
                                        value={dockerHost}
                                        onChange={(e) => setDockerHost(e.target.value)}
                                        className='bg-brand-main-900 border-brand-main-600'
                                    />
                                    <p className='text-xs text-white/50'>
                                        Optional: specify a remote Docker host (e.g., tcp://remote:2375)
                                    </p>
                                </div>
                            </>
                        )}
                    </div>

                    {/* Advanced Settings */}
                    <div className='space-y-4'>
                        <h3 className='text-sm font-medium text-white/80 border-b border-brand-main-600 pb-2'>
                            Advanced Settings
                        </h3>

                        <div className='grid grid-cols-3 gap-4'>
                            <div className='space-y-2'>
                                <Label htmlFor='timeoutMs'>Timeout (ms)</Label>
                                <Input
                                    id='timeoutMs'
                                    type='number'
                                    value={timeoutMs}
                                    onChange={(e) => setTimeoutMs(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='memoryMb'>Memory (MB)</Label>
                                <Input
                                    id='memoryMb'
                                    type='number'
                                    value={memoryMb}
                                    onChange={(e) => setMemoryMb(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='maxRetries'>Max Retries</Label>
                                <Input
                                    id='maxRetries'
                                    type='number'
                                    value={maxRetries}
                                    onChange={(e) => setMaxRetries(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                            </div>
                        </div>
                    </div>

                    <div className='flex justify-end gap-3 pt-4'>
                        <Button
                            type='button'
                            variant='ghost'
                            onClick={handleClose}
                            disabled={updateFunctionMutation.isPending}
                        >
                            Cancel
                        </Button>
                        <Button
                            type='submit'
                            disabled={updateFunctionMutation.isPending || !isValid}
                        >
                            {updateFunctionMutation.isPending ? 'Saving...' : 'Save Changes'}
                        </Button>
                    </div>
                </form>
            </DialogContent>
        </Dialog>
    )
}
