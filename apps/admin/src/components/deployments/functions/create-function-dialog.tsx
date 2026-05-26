import { useState } from 'react'
import { ui, CheckCircle2 } from '@everstacklabs/ui'
import { ExecutionMode } from '@/server/functions'
import {
  useCreateFunction,
  useFunctions,
  useIsolationStatus,
} from '@/hooks/deployments/use-functions'
import { toast } from '@everstacklabs/ui/components'
import { cn } from '@/lib/utils'
import { JSONEditor } from './json-editor'
import { CodeEditor } from './code-editor'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Button,
  Input,
  Label,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
  Textarea,
} = ui

interface CreateFunctionDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type Step = 'basic' | 'mode' | 'config' | 'advanced' | 'success'

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']

export function CreateFunctionDialog({
  open,
  onOpenChange,
}: CreateFunctionDialogProps) {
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
  const [createdFunctionId, setCreatedFunctionId] = useState<string | null>(
    null,
  )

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
      headersStr.split('\n').forEach((line) => {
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
        webhook:
          mode === ExecutionMode.WEBHOOK
            ? {
                url: webhookUrl.trim(),
                method: webhookMethod,
                headers: parseHeaders(webhookHeaders),
                timeoutMs: parseInt(webhookTimeout) || 30000,
              }
            : undefined,
        proxy:
          mode === ExecutionMode.PROXY
            ? {
                baseUrl: proxyBaseUrl.trim(),
                path: proxyPath.trim(),
                method: proxyMethod,
              }
            : undefined,
        isolated:
          mode === ExecutionMode.ISOLATED
            ? {
                runtime,
                code,
                packages: packages
                  .split(/[,\n]/)
                  .map((s) => s.trim())
                  .filter(Boolean),
                dockerHost: dockerHost.trim() || undefined,
              }
            : undefined,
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
        return 'Call your backend or internal service as a reusable tool'
      case ExecutionMode.PROXY:
        return 'Wrap an upstream API as a tool with request mapping'
      case ExecutionMode.ISOLATED:
        return 'Run lightweight custom code in an isolated runtime'
      default:
        return ''
    }
  }

  const stepIndex = ['mode', 'basic', 'config', 'advanced', 'success'].indexOf(step)
  const totalSteps = 4

}
