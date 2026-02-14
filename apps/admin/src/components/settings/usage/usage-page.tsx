import { useLicenseStatus, useRefreshLicense, useLicenseInfo } from '@/hooks/license/use-license-status'
import { Icon } from '@iconify/react'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { cn } from '@everstack/utils/functions/cn'
import { UsageMeter } from './usage-meter'

dayjs.extend(relativeTime)




export function UsagePage() {
    const refreshMutation = useRefreshLicense()
    const { isLocked, isSpendBlocked, isExpiringSoon, isTrialExpiringSoon } = useLicenseInfo()

    const handleRefresh = () => {
        refreshMutation.mutate()
    }

    if (isLoading) {
    }

    if (isError) {
    }

    if (!data) return null

    const { license, usage, gateway } = data

}
