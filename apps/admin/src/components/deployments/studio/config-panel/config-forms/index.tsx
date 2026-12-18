import { AgentMemoryForm, AgentSkillForm, ModelForm, OutputForm } from './agent-resources'
import { AgentToolForm } from './agent-tool-config'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Settings2 } from 'lucide-react'
import { ChildForm, ToolForm, WorkspaceForm } from './integrations'
import { ItemsForm, MergeForm, SetFieldsForm, StopForm, SwitchForm, WaitForm } from './data-config'
import type { StudioNodeType, NodeConfig, AutomationConfigs } from '../../types'
import { StartConfigForm } from './start-config'
import { AuthConfigForm } from './auth-config'
import { RateLimiterConfigForm } from './rate-limiter-config'
import { CacheConfigForm } from './cache-config'
import { RouterConfigForm } from './router-config'
import { LoadBalancerConfigForm } from './load-balancer-config'
import { InputGuardrailsConfigForm } from './input-guardrails-config'
import { OutputGuardrailsConfigForm } from './output-guardrails-config'
import { ProviderConfigForm } from './provider-config'
import { FunctionConfigForm } from './function-config'
import { HttpRequestConfigForm } from './http-request-config'
import { WebhookConfigForm } from './webhook-config'
import { IfElseConfigForm } from './if-else-config'
import { StateConfigForm } from './state-config'
import { NotifyConfigForm } from './notify-config'
import { ResponseConfigForm } from './response-config'
import { AgentConfigForm } from './agent-config-form'
import { MemoryConfigForm } from './memory-config-form'
import { TTSConfigForm } from './tts-config'
import { STTConfigForm } from './stt-config'
import { VoiceCloneConfigForm } from './voice-clone-config'

interface ConfigFormProps {
    nodeType: StudioNodeType
    config: NodeConfig
    onChange: (config: NodeConfig) => void
}

export function ConfigFormForType({ nodeType, config, onChange }: ConfigFormProps) {
    switch (nodeType) {
        case 'agentModel':
            return <ModelForm config={config as AutomationConfigs['agentModel']} onChange={onChange} />
        case 'agentMemory':
            return <AgentMemoryForm config={config as AutomationConfigs['agentMemory']} onChange={onChange} />
        case 'agentSkill':
            return <AgentSkillForm config={config as AutomationConfigs['agentSkill']} onChange={onChange} />
        case 'agentOutput':
            return <OutputForm config={config as AutomationConfigs['agentOutput']} onChange={onChange} />
        case 'agentTool':
            return <AgentToolForm config={config as AutomationConfigs['agentTool']} onChange={onChange} />
        case 'subWorkflow':
            return <ChildForm config={config as AutomationConfigs['subWorkflow']} onChange={onChange} />
        case 'workspace':
            return <WorkspaceForm config={config as AutomationConfigs['workspace']} onChange={onChange} />
        case 'mcpTool':
            return <ToolForm config={config as AutomationConfigs['mcpTool']} onChange={onChange} />
        case 'stop':
            return <StopForm config={config as AutomationConfigs['stop']} onChange={onChange} />
        case 'wait':
            return <WaitForm config={config as AutomationConfigs['wait']} onChange={onChange} />
        case 'switch':
            return <SwitchForm config={config as AutomationConfigs['switch']} onChange={onChange} />
        case 'merge':
            return <MergeForm config={config as AutomationConfigs['merge']} onChange={onChange} />
        case 'setFields':
            return <SetFieldsForm config={config as AutomationConfigs['setFields']} onChange={onChange} />
        case 'items':
            return <ItemsForm config={config as AutomationConfigs['items']} onChange={onChange} />
        case 'start':
            return <StartConfigForm config={config as any} onChange={onChange as any} />
        case 'auth':
            return <AuthConfigForm config={config as any} onChange={onChange as any} />
        case 'rateLimiter':
            return <RateLimiterConfigForm />
        case 'cache':
            return <CacheConfigForm config={config as any} onChange={onChange as any} />
        case 'router':
            return <RouterConfigForm config={config as any} onChange={onChange as any} />
        case 'loadBalancer':
            return <LoadBalancerConfigForm config={config as any} onChange={onChange as any} />
        case 'inputGuardrails':
            return <InputGuardrailsConfigForm config={config as any} onChange={onChange as any} />
        case 'outputGuardrails':
            return <OutputGuardrailsConfigForm config={config as any} onChange={onChange as any} />
        case 'provider':
            return <ProviderConfigForm config={config as any} onChange={onChange as any} />
        case 'function':
            return <FunctionConfigForm config={config as any} onChange={onChange as any} />
        case 'httpRequest':
            return <HttpRequestConfigForm config={config as any} onChange={onChange as any} />
        case 'webhook':
            return <WebhookConfigForm config={config as any} onChange={onChange as any} />
        case 'ifElse':
            return <IfElseConfigForm config={config as any} onChange={onChange as any} />
        case 'state':
            return <StateConfigForm config={config as any} onChange={onChange as any} />
        case 'notify':
            return <NotifyConfigForm config={config as any} onChange={onChange as any} />
        case 'agent':
            return <AgentConfigForm config={config as any} onChange={onChange as any} />
        case 'memory':
            return <MemoryConfigForm config={config as any} onChange={onChange as any} />
        case 'response':
            return <ResponseConfigForm config={config as any} onChange={onChange as any} />
        case 'tts':
            return <TTSConfigForm config={config as any} onChange={onChange as any} />
        case 'stt':
            return <STTConfigForm config={config as any} onChange={onChange as any} />
        case 'voiceClone':
            return <VoiceCloneConfigForm config={config as any} onChange={onChange as any} />
        default:
            return <ListEmpty compact icon={Settings2} title="No settings">
                This node has no configurable options.
            </ListEmpty>
    }
}
