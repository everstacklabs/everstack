import {
  SiAstro, SiDjango, SiExpress, SiFastapi, SiFlask, SiNextdotjs,
  SiNuxt, SiReact, SiSvelte, SiVite,
} from '@everstack/ui/icons'
import type { ComponentType } from 'react'
import nodeLogo from '@/assets/logos/node.svg'
import pythonLogo from '@/assets/logos/python.svg'
import { cn } from '@/lib/utils'

function VueLogo({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden>
      <path fill="#41B883" d="M0 1.61h4.8L12 14.08l7.2-12.47H24L12 22.39z" />
      <path fill="#35495E" d="M4.8 1.61h5.14L12 5.16l2.06-3.55h5.14L12 14.08z" />
    </svg>
  )
}

type Framework = {
  name: string
  Icon: ComponentType<{ className: string; color?: string }>
  color?: string
}

const monochrome = 'text-neutral-100 light:text-neutral-900'
const frameworks = new Map<string, Framework>([
  ['vue', { name: 'Vue', Icon: VueLogo }],
  ['astro', { name: 'Astro', Icon: SiAstro }],
  ['django', { name: 'Django', Icon: SiDjango, color: 'text-[#44B78B] light:text-[#092E20]' }],
  ['express', { name: 'Express', Icon: SiExpress, color: monochrome }],
  ['fastapi', { name: 'FastAPI', Icon: SiFastapi }],
  ['flask', { name: 'Flask', Icon: SiFlask, color: monochrome }],
  ['next', { name: 'Next.js', Icon: SiNextdotjs, color: monochrome }],
  ['node', { name: 'Node.js', Icon: ({ className }) => <img alt="" src={nodeLogo} className={className} /> }],
  ['python', { name: 'Python', Icon: ({ className }) => <img alt="" src={pythonLogo} className={className} /> }],
  ['nuxt', { name: 'Nuxt', Icon: SiNuxt, color: 'text-[#00DC82] light:text-[#008A55]' }],
  ['react', { name: 'React', Icon: SiReact, color: 'text-[#61DAFB] light:text-[#087EA4]' }],
  ['svelte', { name: 'Svelte', Icon: SiSvelte }],
  ['sveltekit', { name: 'SvelteKit', Icon: SiSvelte }],
  ['vite', { name: 'Vite', Icon: SiVite }],
])

export function frameworkFor(label?: string) {
  return frameworks.get(label?.toLowerCase().replace(/\.?js$/, '') ?? '')
}

export function FrameworkLogo({ framework, className }: { framework: Framework; className: string }) {
  const { Icon, color } = framework
  return <Icon aria-hidden color={color ? 'currentColor' : 'default'} className={cn(className, color)} />
}
