import { describe, it, expect } from 'vitest'
import { normalizeProviderId, providerDisplayName } from './extract-provider-name'
import { getProviderAsset } from '@/components/providers/provider-icon'

describe('provider names from real attribute values', () => {
  it.each([
    ['aws.bedrock', 'aws-bedrock', 'AWS Bedrock'],
    ['azure.ai.openai', 'azure-openai', 'Azure OpenAI'],
    ['gcp.vertex_ai', 'vertex-ai', 'Vertex AI'],
    ['gcp.gemini', 'google', 'Google'],
    ['mistral_ai', 'mistral', 'Mistral'],
    ['x_ai', 'xai', 'xAI'],
    ['OpenAI', 'openai', 'OpenAI'],
    ['anthropic', 'anthropic', 'Anthropic'],
  ])('%s → %s (%s), with a logo', (raw, id, name) => {
    expect(normalizeProviderId(raw)).toBe(id)
    expect(providerDisplayName(raw)).toBe(name)
    expect(getProviderAsset(normalizeProviderId(raw)).type).toBe('image')
  })
})
