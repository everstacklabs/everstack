import { Box, Cog, FolderOpen, Globe, LayoutGrid } from 'lucide-react'
import postgres from '@/assets/logos/postgres.svg'
import redis from '@/assets/logos/redis.svg'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { frameworkFor, FrameworkLogo } from '@/components/hosting/framework-logo'
import { cn } from '@/lib/utils'
import type { PlaceMarkRef } from './places'

/**
 * A place's logo in the sidebar: the framework or image it runs, or its
 * service. Light on purpose: the sidebar draws it on every page and never
 * fetches a picture for it.
 */
export function PlaceMark({ mark, project = false, size = 16, className }: {
  mark?: PlaceMarkRef; project?: boolean; size?: number; className?: string
}) {
  const style = { width: size, height: size }
  const icon = cn('shrink-0 text-brand-main-300', className)
  if (!mark) {
    const Icon = project ? LayoutGrid : Box
    return <Icon aria-hidden style={style} className={icon} />
  }
  const { kind, image, framework: label } = mark
  if (kind === 'postgres' || kind === 'redis') return <img alt="" src={kind === 'postgres' ? postgres : redis} style={style} className={cn('shrink-0', className)} />
  if (kind === 'bucket') return <FolderOpen aria-hidden style={style} className={icon} />
  if (kind === 'site') return <Globe aria-hidden style={style} className={icon} />
  if (kind === 'sandbox')
    return image === 'ubuntu' ? <img alt="" src={ubuntu} style={style} className={cn('shrink-0', className)} /> : <Box aria-hidden style={style} className={icon} />
  const framework = frameworkFor(label) ?? frameworkFor(image)
  if (framework) return <span style={style} className={cn('grid shrink-0 place-items-center', className)}><FrameworkLogo framework={framework} className="size-full" /></span>
  const Icon = kind === 'worker' ? Cog : Globe
  return <Icon aria-hidden style={style} className={icon} />
}
