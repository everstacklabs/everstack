import { useLicenseStatus, useRefreshLicense, useLicenseInfo } from '@/hooks/license/use-license-status'
import { Icon } from '@iconify/react'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { cn } from '@everstack/utils/functions/cn'
import { UsageMeter } from './usage-meter'
import { Link } from '@tanstack/react-router'

dayjs.extend(relativeTime)


export function UsagePage() {
    const refreshMutation = useRefreshLicense()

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
