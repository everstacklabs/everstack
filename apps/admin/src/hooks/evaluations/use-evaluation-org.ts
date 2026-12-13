import { useSession } from '@/hooks/auth'

// Keep all evaluation queries aligned with the session's transport tenant.
export function useOrganizationId(): string {
  const { data: session } = useSession()
  return session?.user?.organizations?.[0]?.id ?? ''
}
