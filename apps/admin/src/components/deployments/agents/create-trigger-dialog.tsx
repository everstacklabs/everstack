import { useState } from 'react'
import { SelectionCard } from '@/components/common/selection-card'
import { useCreateTrigger } from '@/hooks/deployments/use-agent-triggers'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { ui } from '@everstack/ui'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter, Button, Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Textarea } = ui

const NO_WORKFLOW = '__agent__'

type Props = {
    agentId: string
    open: boolean
    onOpenChange: (open: boolean) => void
}

export function CreateTriggerDialog({ agentId, open, onOpenChange }: Props) {
    const createTrigger = useCreateTrigger()
    const { data: agents = [] } = useAgents()
    const { data: workflows = [] } = useWorkflows()
    const [step, setStep] = useState<'type' | 'config' | 'limits'>('type')
    const [triggerType, setTriggerType] = useState<string>('')
    const [name, setName] = useState('')
    const [cronExpression, setCronExpression] = useState('')
    const [cronTimezone, setCronTimezone] = useState('UTC')
    const [eventSourceAgentId, setEventSourceAgentId] = useState('')
    const [eventType, setEventType] = useState('session.end')
    const [inputTemplate, setInputTemplate] = useState('')
    const [workflowId, setWorkflowId] = useState('')
    const [maxRetries, setMaxRetries] = useState(0)
    const [timeoutSeconds, setTimeoutSeconds] = useState(300)
    const [maxConcurrent, setMaxConcurrent] = useState(1)

    const [webhookResult, setWebhookResult] = useState<{ secret: string; url: string } | null>(null)

    const resetForm = () => {
        setStep('type')
        setTriggerType('')
        setName('')
        setCronExpression('')
        setCronTimezone('UTC')
        setEventSourceAgentId('')
        setEventType('session.end')
        setInputTemplate('')
        setWorkflowId('')
        setMaxRetries(0)
        setTimeoutSeconds(300)
        setMaxConcurrent(1)
        setWebhookResult(null)
    }

    const handleCreate = async () => {
        const result = await createTrigger.mutateAsync({
            agentId,
            name,
            triggerType,
            cronExpression: triggerType === 'cron' ? cronExpression : undefined,
            cronTimezone: triggerType === 'cron' ? cronTimezone : undefined,
            eventSourceAgentId: triggerType === 'event' ? eventSourceAgentId : undefined,
            eventType: triggerType === 'event' ? eventType : undefined,
            inputTemplate: inputTemplate || undefined,
            workflowId: workflowId || undefined,
            maxRetries,
            timeoutSeconds,
            maxConcurrent,
        })

        if (triggerType === 'webhook' && result.webhookSecret) {
            setWebhookResult({ secret: result.webhookSecret, url: result.webhookUrl })
        } else {
            resetForm()
            onOpenChange(false)
        }
    }

    const handleClose = () => {
        resetForm()
        onOpenChange(false)
    }

    const configurationComplete =
        triggerType === 'cron'
            ? cronExpression.trim().length > 0 && cronTimezone.trim().length > 0
            : triggerType === 'event'
              ? eventSourceAgentId.length > 0 && eventType.length > 0
              : triggerType === 'webhook'

}
