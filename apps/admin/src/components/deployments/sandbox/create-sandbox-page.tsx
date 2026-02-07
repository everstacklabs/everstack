import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useCreateSandbox } from '@/hooks/deployments/use-sandbox'
import type { CreateSandboxParams } from '@/server/sandbox'
import { EnvironmentCard } from './environment-card'

const { Button, Input, Label, Select, SelectTrigger, SelectValue, SelectContent, SelectItem } = ui

const ENVIRONMENT_PRESETS = [
    { id: 'node', name: 'Node.js', description: 'JavaScript/TypeScript runtime', icon: 'simple-icons:nodedotjs', iconColor: '#5FA04E', imageTag: 'node:22-slim' },
    { id: 'deno', name: 'Deno', description: 'Secure TypeScript runtime', icon: 'simple-icons:deno', iconColor: '#70FFAF', imageTag: 'denoland/deno:latest' },
    { id: 'python', name: 'Python', description: 'Python 3 with pip', icon: 'simple-icons:python', iconColor: '#3776AB', imageTag: 'python:3.12-slim' },
    { id: 'rust', name: 'Rust', description: 'Rust with cargo', icon: 'simple-icons:rust', iconColor: '#DEA584', imageTag: 'rust:1-slim' },
    { id: 'custom', name: 'Custom', description: 'Use any Docker image', icon: 'heroicons:cube-transparent', iconColor: '#a78bfa', imageTag: '', isCustom: true },
] as const

type PresetId = (typeof ENVIRONMENT_PRESETS)[number]['id']

export function CreateSandboxPage() {
    const navigate = useNavigate()
    const createMutation = useCreateSandbox()

    const [step, setStep] = useState<1 | 2>(1)
    const [selectedPreset, setSelectedPreset] = useState<PresetId | null>(null)
    const [customImage, setCustomImage] = useState('')

    const [cpuLimit, setCpuLimit] = useState(1)
    const [memoryMb, setMemoryMb] = useState(512)
    const [timeoutSeconds, setTimeoutSeconds] = useState(300)
    const [networkMode, setNetworkMode] = useState('deny')

    const resolvedImage = selectedPreset === 'custom'
        ? customImage
        : ENVIRONMENT_PRESETS.find((p) => p.id === selectedPreset)?.imageTag ?? ''

    const canContinue = selectedPreset !== null && (selectedPreset !== 'custom' || customImage.trim().length > 0)

    const handleCreate = () => {
        const params: CreateSandboxParams = {
            image: resolvedImage,
            cpuLimit: cpuLimit,
            memoryMb: memoryMb,
            timeoutSeconds: timeoutSeconds,
            networkMode: networkMode,
        }
        createMutation.mutate(params, {
            onSuccess: () => toast.success('Sandbox created successfully'),
            onError: () => toast.error('Failed to create sandbox'),
        })
        toast.info(`Creating sandbox with ${resolvedImage}...`)
        navigate({ to: '/deployments/sandboxes', search: { tab: 'instances' } })
    }

}
