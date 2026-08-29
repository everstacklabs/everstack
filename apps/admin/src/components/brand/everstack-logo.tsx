import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

type EverstackLogoVariant = 'mark' | 'wordmark'

interface EverstackLogoProps
  extends Omit<ComponentProps<'span'>, 'children'> {
  variant?: EverstackLogoVariant
  label?: string
}

export function EverstackLogo({
  variant = 'mark',
  label = 'Everstack',
  className,
  ...props
}: EverstackLogoProps) {
  const isMark = variant === 'mark'
  const asset = isMark ? 'everstack-mark' : 'everstack-wordmark'

}
