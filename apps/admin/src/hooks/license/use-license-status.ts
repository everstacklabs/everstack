import { getLicenseStatus, refreshLicenseStatus } from '@/server/license'

/**
 * Query key factory for license-related queries
 */
export const licenseKeys = {
    all: ['license'] as const,
    status: () => [...licenseKeys.all, 'status'] as const,
}

export function useLicenseStatus(options?: {
    /** Enable/disable automatic polling (default: true) */
    enablePolling?: boolean
    pollingInterval?: number
}) {
    const enablePolling = options?.enablePolling ?? true

}

/**
 * Hook to manually refresh license status from the license service
 * 
 * This triggers an immediate sync with the license service,
 * bypassing the cached state.
 */
export function useRefreshLicense() {
    const queryClient = useQueryClient()

    return useMutation({
        // Show loading state for at least 500ms for better UX
        meta: {
            minLoadingTime: 500,
        },
    })
}

/**
 * Helper hook that combines license status with computed properties
 */
export function useLicenseInfo() {
    const { data, ...query } = useLicenseStatus()




    return {
        data,
        ...query,
        // Computed properties
        isLocked,
        isExpiringSoon,
        isTrialExpiringSoon,
        usagePercentages,
        isApproachingLimit,
        isOverLimit,
    }
}

/**
 * Hook that returns a formatted, human-readable license summary
 */
export function useLicenseSummary() {
    const { data } = useLicenseStatus()

    if (!data) return null

    const { license, usage, gateway } = data

    const daysUntilExpiry = expiryDate
        ? Math.ceil((expiryDate.getTime() - Date.now()) / (1000 * 60 * 60 * 24))
        : null

    return {
        expiryDate,
        trialExpiryDate,
        daysUntilExpiry,
        daysUntilTrialExpiry,
    }
}

