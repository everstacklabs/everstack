import { createFileRoute } from '@tanstack/react-router'
import { DataRetentionPage } from '@/components/settings/retention/data-retention-page'

export const Route = createFileRoute('/settings/gateway')({
  component: DataRetentionPage,
})
