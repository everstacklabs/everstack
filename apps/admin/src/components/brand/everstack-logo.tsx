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
  const asset = variant === 'mark' ? 'everstack-mark' : 'everstack-wordmark'

}
