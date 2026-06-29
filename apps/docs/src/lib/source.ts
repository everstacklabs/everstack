import { loader } from 'fumadocs-core/source';
import { docs } from 'fumadocs-mdx:collections/server';
import { createElement, type ReactElement } from 'react';
import { icons as lucideIcons } from 'lucide-react';
import {
  AnthropicIcon,
  ClaudeIcon,
  GeminiIcon,
  MoonshotIcon,
  OpenAIIcon,
  ZhipuIcon,
} from '@/components/provider-icons';

// Coding-agent / provider brand logos usable as a page's `icon` (renders in the
// sidebar tree and breadcrumb). Any name not listed here falls back to a Lucide
// icon, preserving the previous behaviour for every other page.
const providerIcons: Record<string, () => ReactElement> = {
  claude: ClaudeIcon,
  anthropic: AnthropicIcon,
  gemini: GeminiIcon,
  openai: OpenAIIcon,
  moonshot: MoonshotIcon,
  zhipu: ZhipuIcon,
};

export const source = loader({
  source: docs.toFumadocsSource(),
  baseUrl: '/',
  icon(icon) {
    if (!icon) return undefined;
    const Provider = providerIcons[icon];
    if (Provider) return createElement(Provider);
    if (icon in lucideIcons) {
      return createElement(lucideIcons[icon as keyof typeof lucideIcons]);
    }
    return undefined;
  },
});
