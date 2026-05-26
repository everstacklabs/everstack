import { Iconify } from '@everstacklabs/ui'
import { cn } from '@everstacklabs/utils/functions/cn'

// Unified mapping for provider assets - returns either image path or icon name
export function getProviderAsset(providerName: string): {
  type: 'image' | 'icon'
  value: string
} {
  // Handle empty, null, undefined, or "N/A" cases
  if (!providerName || providerName.toLowerCase() === 'N/A') {
    return { type: 'icon', value: 'hugeicons:ai-cloud' }
  }

  const assetMap: Record<string, { type: 'image' | 'icon'; value: string }> = {
    // Providers with images
    google: { type: 'image', value: '/providers/gemini.png' },
    cohere: { type: 'image', value: '/providers/cohere.png' },
    mistral: { type: 'image', value: '/providers/mistral.png' },
    openrouter: { type: 'image', value: '/providers/openrouter.png' },
    huggingface: { type: 'image', value: '/providers/huggingface.png' },
    qwen: { type: 'image', value: '/providers/qwen.png' },
    minimax: { type: 'image', value: '/providers/minimax.png' },
    moonshot: { type: 'image', value: '/providers/moonshot.png' },

    // Providers with icons
    openai: { type: 'icon', value: 'simple-icons:openai' },
    ollama: { type: 'icon', value: 'simple-icons:ollama' },
    anthropic: { type: 'icon', value: 'simple-icons:anthropic' },
    azure: { type: 'icon', value: 'simple-icons:microsoftazure' },
    'azure-openai': { type: 'icon', value: 'simple-icons:microsoftazure' },
    aws: { type: 'icon', value: 'simple-icons:amazonaws' },
    'aws-bedrock': { type: 'icon', value: 'simple-icons:amazonaws' },
    'vertex-ai': { type: 'icon', value: 'simple-icons:googlecloud' },
    deepseek: { type: 'icon', value: 'ri:deepseek-fill' },
    groq: { type: 'icon', value: 'simple-icons:groq' },
    together: { type: 'icon', value: 'simple-icons:togetherai' },
    fireworks: { type: 'icon', value: 'material-icon-theme:fireworks' },
    xai: { type: 'icon', value: 'simple-icons:xai' },
    perplexity: { type: 'icon', value: 'simple-icons:perplexity' },
    cerebras: { type: 'icon', value: 'simple-icons:cerebras' },
    'nvidia-nim': { type: 'icon', value: 'simple-icons:nvidia' },
  }

  return (
    assetMap[providerName.toLowerCase()] || {
      type: 'icon',
      value: 'hugeicons:ai-cloud',
    }
  )
}

// Component for provider icons
interface ProviderIconProps {
  providerName: string
  isActive: boolean
  size?: 'sm' | 'md' | 'lg'
}

const sizeClasses = {
  sm: 'size-4',
  md: 'size-5',
  lg: 'size-6',
}

export function ProviderIcon({ providerName, size = 'lg' }: ProviderIconProps) {
  const asset = getProviderAsset(providerName)

  // Only render if it's an icon type
  if (asset.type !== 'icon') {
    return null
  }

  return <Iconify.Icon icon={asset.value} className={cn(sizeClasses[size])} />
}

// Component for provider images
interface ProviderImageProps {
  providerName: string
  isActive: boolean
  size?: 'sm' | 'md' | 'lg'
}

export function ProviderImage({
  providerName,
  isActive,
  size = 'lg',
}: ProviderImageProps) {
  const asset = getProviderAsset(providerName)

  // If it's not an image type, fallback to icon
  if (asset.type !== 'image') {
    return (
      <ProviderIcon
        providerName={providerName}
        isActive={isActive}
        size={size}
      />
    )
  }

  return (
    <div className="relative">
      <img
        src={asset.value}
        alt={`${providerName} logo`}
        className={cn(sizeClasses[size], 'object-contain')}
        onError={(e) => {
          // Hide image and show fallback icon
          const target = e.target as HTMLImageElement
          target.style.display = 'none'
          const fallbackIcon = target.parentElement?.querySelector(
            '.fallback-icon',
          ) as HTMLElement
          if (fallbackIcon) {
            fallbackIcon.style.display = 'block'
          }
        }}
      />
      <Iconify.Icon
        icon="hugeicons:ai-cloud-01"
        className={cn(
          sizeClasses[size],
          'fallback-icon absolute inset-0 hidden',
          isActive ? 'text-brand-secondary-500' : 'text-white/70',
        )}
      />
    </div>
  )
}

// Unified component that handles conditional logic internally
interface ProviderDisplayProps {
  providerName: string
  isActive: boolean
  useImage?: boolean
  size?: 'sm' | 'md' | 'lg'
}

export function ProviderDisplay({
  providerName,
  isActive,
  useImage = true,
  size = 'lg',
}: ProviderDisplayProps) {
  const asset = getProviderAsset(providerName)

  // If useImage is false, always use icon
  if (!useImage) {
    return (
      <ProviderIcon
        providerName={providerName}
        isActive={isActive}
        size={size}
      />
    )
  }

  // If the asset is an image type, use the image component
  if (asset.type === 'image') {
    return (
      <ProviderImage
        providerName={providerName}
        isActive={isActive}
        size={size}
      />
    )
  }

  // Otherwise use icon
  return (
    <ProviderIcon providerName={providerName} isActive={isActive} size={size} />
  )
}

// Shared provider name formatter — use everywhere provider names are displayed
export function formatProviderName(name: string): string {
  const map: Record<string, string> = {
    openai: 'OpenAI',
    anthropic: 'Anthropic',
    google: 'Google',
    cohere: 'Cohere',
    'azure-openai': 'Azure OpenAI',
    'aws-bedrock': 'AWS Bedrock',
    'vertex-ai': 'Vertex AI',
    huggingface: 'HuggingFace',
    ollama: 'Ollama',
    deepseek: 'DeepSeek',
    groq: 'Groq',
    together: 'Together AI',
    fireworks: 'Fireworks',
    xai: 'xAI',
    perplexity: 'Perplexity',
    cerebras: 'Cerebras',
    mistral: 'Mistral',
    'nvidia-nim': 'NVIDIA NIM',
    minimax: 'MiniMax',
    moonshot: 'Moonshot',
    qwen: 'Qwen',
    openrouter: 'OpenRouter',
  }
  return map[name.toLowerCase()] ?? name
}
