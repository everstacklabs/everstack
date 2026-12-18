import type { Client } from '@everstack/client'
import type { BillingService } from '@everstack/proto/everstack/billing/v1/billing_service_pb'

// The shared key editor uses the spend-limit request types for local budgets.
// The self-hosted app creates no subscription or billing transport.
export type BillingClient = Pick<
  Client<typeof BillingService>,
  'getSpendLimits' | 'getSpendStatus' | 'setSpendLimit' | 'deleteSpendLimit'
>
