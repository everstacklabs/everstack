import { useState } from 'react'
import { ui, CheckCircle2 } from '@everstack/ui'
import { ExecutionMode } from '@/server/functions'
import { useCreateFunction, useFunctions, useIsolationStatus } from '@/hooks/deployments/use-functions'
import { toast } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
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
    Textarea
} = ui

interface CreateFunctionDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
}

type Step = 'basic' | 'mode' | 'config' | 'advanced' | 'success'

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']

export function CreateFunctionDialog({ open, onOpenChange }: CreateFunctionDialogProps) {
    const [step, setStep] = useState<Step>('mode')

    // Basic info
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')

    // Mode selection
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

    // Advanced settings
    const [timeoutMs, setTimeoutMs] = useState('30000')
    const [memoryMb, setMemoryMb] = useState('128')
    const [maxRetries, setMaxRetries] = useState('3')

    // Isolated config
    const [runtime, setRuntime] = useState('nodejs20')
    const [packages, setPackages] = useState('')
    const [dockerHost, setDockerHost] = useState('')

    // Parameters (JSON Schema)
    const [parametersJson, setParametersJson] = useState('')

    // Success state
    const [createdFunctionId, setCreatedFunctionId] = useState<string | null>(null)

    const createFunctionMutation = useCreateFunction()
    const listFunctionsQuery = useFunctions()

    const isolationStatus = useIsolationStatus()
    const isIsolationAvailable = isolationStatus.data?.available ?? false

    const parseHeaders = (headersStr: string): { [key: string]: string } => {
        if (!headersStr.trim()) return {}
        try {
            return JSON.parse(headersStr)
        } catch {
            // Try parsing as key: value pairs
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

    const handleSubmit = async () => {
        try {
            const params = parseParameters()

            const response = await createFunctionMutation.mutateAsync({
                name: name.trim(),
                description: description.trim() || undefined,
                mode,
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

            if (response.function?.id) {
                setCreatedFunctionId(response.function.id)
                setStep('success')
                toast.success('Function created successfully!')
            }
        } catch (error) {
            console.error('Failed to create function:', error)
            toast.error('Failed to create function')
        }
    }

    const handleClose = () => {
        // Reset form
        setStep('mode')
        setName('')
        setDescription('')
        setMode(ExecutionMode.WEBHOOK)
        setWebhookUrl('')
        setWebhookMethod('POST')
        setWebhookHeaders('')
        setWebhookTimeout('30000')
        setProxyBaseUrl('')
        setProxyPath('')
        setProxyMethod('POST')
        setRuntime('nodejs20')
        setCode('')
        setPackages('')
        setDockerHost('')
        setTimeoutMs('30000')
        setMemoryMb('128')
        setMaxRetries('3')
        setParametersJson('')
        setCreatedFunctionId(null)
        onOpenChange(false)
        listFunctionsQuery.refetch()
    }

    const canProceedFromBasic = name.trim().length > 0
    const canProceedFromMode = mode !== ExecutionMode.UNSPECIFIED
    const canProceedFromConfig = () => {
        if (mode === ExecutionMode.WEBHOOK) {
            return webhookUrl.trim().length > 0
        }
        if (mode === ExecutionMode.PROXY) {
            return proxyBaseUrl.trim().length > 0
        }
        if (mode === ExecutionMode.ISOLATED) {
            return code.trim().length > 0
        }
        return true
    }

    const getModeDescription = (mode: ExecutionMode): string => {
        switch (mode) {
            case ExecutionMode.WEBHOOK:
                return 'Call an external HTTP endpoint when the function is invoked'
            case ExecutionMode.PROXY:
                return 'Proxy requests to an external API with parameter mapping'
            case ExecutionMode.ISOLATED:
                return 'Run custom code in an isolated sandbox environment'
            default:
                return ''
        }
    }

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className='w-[650px] max-h-[90vh] overflow-y-auto scrollbar-macos'>
                {step === 'mode' && (
                    <>
                        <DialogTitle>Select Execution Mode</DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Step 1 of 4: Choose how your function will be executed.
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            <div className='grid gap-3'>
                                {[ExecutionMode.WEBHOOK, ExecutionMode.PROXY, ExecutionMode.ISOLATED].map((m) => {
                                    const isDisabled = m === ExecutionMode.ISOLATED && !isIsolationAvailable
                                    return (
                                    <button
                                        key={m}
                                        type='button'
                                        onClick={() => !isDisabled && setMode(m)}
                                        disabled={isDisabled}
                                        className={cn(
                                            'p-4 rounded-lg border text-left transition-colors',
                                        )}
                                    >
                                        <div className='flex items-center justify-between'>
                                            <span className='font-medium'>
                                                {m === ExecutionMode.WEBHOOK && 'Webhook'}
                                                {m === ExecutionMode.PROXY && 'Proxy'}
                                                {m === ExecutionMode.ISOLATED && 'Isolated'}
                                            </span>
                                            {isDisabled && (
                                                <span className='text-xs text-yellow-400/80 bg-yellow-400/10 px-2 py-0.5 rounded'>
                                                    Docker unavailable
                                                </span>
                                            )}
                                        </div>
                                        <p className='text-sm text-white/60 mt-1'>
                                            {getModeDescription(m)}
                                        </p>
                                        {isDisabled && (
                                            <p className='text-xs text-yellow-400/60 mt-1'>
                                                Start Docker to use isolated functions.
                                            </p>
                                        )}
                                    </button>
                                    )
                                })}
                            </div>

                            <div className='flex justify-end gap-3 pt-4'>
                                <Button type='button' variant='ghost' onClick={handleClose}>
                                    Cancel
                                </Button>
                                <Button
                                    type='button'
                                    onClick={() => setStep('basic')}
                                    disabled={!canProceedFromMode}
                                >
                                    Next
                                </Button>
                            </div>
                        </div>
                    </>
                )}

                {step === 'basic' && (
                    <>
                        <DialogTitle>Create New Function</DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Step 2 of 4: Enter basic information about your function.
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            <div className='space-y-2'>
                                <Label htmlFor='name'>Name *</Label>
                                <Input
                                    id='name'
                                    placeholder='get_weather'
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    required
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>
                                    A unique name for your function. Use snake_case for tool compatibility.
                                </p>
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='description'>Description</Label>
                                <Textarea
                                    id='description'
                                    placeholder='Get current weather for a given location'
                                    value={description}
                                    onChange={(e) => setDescription(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600 min-h-[80px]'
                                />
                                <p className='text-xs text-white/50'>
                                    A brief description of what this function does. This will be shown to LLMs.
                                </p>
                            </div>

                            {mode !== ExecutionMode.ISOLATED && (
                                <div className='space-y-2'>
                                    <Label htmlFor='parameters'>Parameters (JSON Schema)</Label>
                                    <JSONEditor
                                        value={parametersJson}
                                        onChange={setParametersJson}
                                        height='160px'
                                        placeholder={`{
  "type": "object",
  "properties": {
    "location": {
      "type": "string",
      "description": "City name"
    }
  },
  "required": ["location"]
}`}
                                    />
                                    <p className='text-xs text-white/50'>
                                        Optional JSON Schema defining the function's parameters for tool use.
                                    </p>
                                </div>
                            )}

                            <div className='flex justify-between pt-4'>
                                <Button type='button' variant='ghost' onClick={() => setStep('mode')}>
                                    Back
                                </Button>
                                <Button
                                    type='button'
                                    onClick={() => setStep('config')}
                                    disabled={!canProceedFromBasic}
                                >
                                    Next
                                </Button>
                            </div>
                        </div>
                    </>
                )}

                {step === 'config' && (
                    <>
                        <DialogTitle>Configure {mode === ExecutionMode.WEBHOOK ? 'Webhook' : mode === ExecutionMode.PROXY ? 'Proxy' : 'Isolated'}</DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Step 3 of 4: Enter the configuration for your {mode === ExecutionMode.WEBHOOK ? 'webhook' : mode === ExecutionMode.PROXY ? 'proxy' : 'isolated function'}.
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            {mode === ExecutionMode.WEBHOOK && (
                                <>
                                    <div className='space-y-2'>
                                        <Label htmlFor='webhookUrl'>URL *</Label>
                                        <Input
                                            id='webhookUrl'
                                            placeholder='https://api.example.com/weather'
                                            value={webhookUrl}
                                            onChange={(e) => setWebhookUrl(e.target.value)}
                                            required
                                            className='bg-brand-main-900 border-brand-main-600'
                                        />
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='webhookMethod'>Method</Label>
                                        <Select
                                            value={webhookMethod}
                                            onValueChange={setWebhookMethod}
                                        >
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
                                        <Label htmlFor='webhookHeaders'>Headers (JSON)</Label>
                                        <JSONEditor
                                            value={webhookHeaders}
                                            onChange={setWebhookHeaders}
                                            height='100px'
                                            placeholder={`{"Authorization": "Bearer token"}`}
                                        />
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='webhookTimeout'>Timeout (ms)</Label>
                                        <Input
                                            id='webhookTimeout'
                                            type='number'
                                            placeholder='30000'
                                            value={webhookTimeout}
                                            onChange={(e) => setWebhookTimeout(e.target.value)}
                                            className='bg-brand-main-900 border-brand-main-600'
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
                                            placeholder='https://api.example.com'
                                            value={proxyBaseUrl}
                                            onChange={(e) => setProxyBaseUrl(e.target.value)}
                                            required
                                            className='bg-brand-main-900 border-brand-main-600'
                                        />
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='proxyPath'>Path</Label>
                                        <Input
                                            id='proxyPath'
                                            placeholder='/v1/weather'
                                            value={proxyPath}
                                            onChange={(e) => setProxyPath(e.target.value)}
                                            className='bg-brand-main-900 border-brand-main-600'
                                        />
                                    </div>

                                    <div className='space-y-2'>
                                        <Label htmlFor='proxyMethod'>Method</Label>
                                        <Select
                                            value={proxyMethod}
                                            onValueChange={setProxyMethod}
                                        >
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

                            <div className='flex justify-between pt-4'>
                                <Button type='button' variant='ghost' onClick={() => setStep('basic')}>
                                    Back
                                </Button>
                                <Button
                                    type='button'
                                    onClick={() => setStep('advanced')}
                                    disabled={!canProceedFromConfig()}
                                >
                                    Next
                                </Button>
                            </div>
                        </div>
                    </>
                )}

                {step === 'advanced' && (
                    <>
                        <DialogTitle>Advanced Settings</DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Step 4 of 4: Configure advanced execution settings (optional).
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            <div className='space-y-2'>
                                <Label htmlFor='timeoutMs'>Execution Timeout (ms)</Label>
                                <Input
                                    id='timeoutMs'
                                    type='number'
                                    placeholder='30000'
                                    value={timeoutMs}
                                    onChange={(e) => setTimeoutMs(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>Maximum time the function can run</p>
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='memoryMb'>Memory Limit (MB)</Label>
                                <Input
                                    id='memoryMb'
                                    type='number'
                                    placeholder='128'
                                    value={memoryMb}
                                    onChange={(e) => setMemoryMb(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>Memory allocated for the function</p>
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='maxRetries'>Max Retries</Label>
                                <Input
                                    id='maxRetries'
                                    type='number'
                                    placeholder='3'
                                    value={maxRetries}
                                    onChange={(e) => setMaxRetries(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>Number of retries on failure</p>
                            </div>

                            <div className='flex justify-between pt-4'>
                                <Button type='button' variant='ghost' onClick={() => setStep('config')}>
                                    Back
                                </Button>
                                <Button
                                    type='button'
                                    onClick={handleSubmit}
                                    disabled={createFunctionMutation.isPending}
                                >
                                    {createFunctionMutation.isPending ? 'Creating...' : 'Create Function'}
                                </Button>
                            </div>
                        </div>
                    </>
                )}

                {step === 'success' && (
                    <>
                        <DialogTitle className='flex items-center gap-2'>
                            <CheckCircle2 className='text-green-400' size={24} />
                            Function Created Successfully
                        </DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Your function is ready to use with chat completions.
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            <div className='bg-brand-main-900 rounded-lg p-4 border border-brand-main-600'>
                                <p className='text-sm'>
                                    <span className='text-white/70'>Function ID: </span>
                                    <code className='font-mono text-white'>{createdFunctionId}</code>
                                </p>
                                <p className='text-sm mt-2'>
                                    <span className='text-white/70'>Name: </span>
                                    <code className='font-mono text-white'>{name}</code>
                                </p>
                            </div>

                            <div className='bg-blue-500/10 border border-blue-500/30 rounded-lg p-4'>
                                <p className='text-sm text-blue-300'>
                                    Use this function name in your chat completion's <code className='font-mono'>tools</code> array to enable function calling.
                                </p>
                            </div>

                            <div className='flex justify-end pt-4'>
                                <Button onClick={handleClose}>Done</Button>
                            </div>
                        </div>
                    </>
                )}
            </DialogContent>
        </Dialog>
    )
}
