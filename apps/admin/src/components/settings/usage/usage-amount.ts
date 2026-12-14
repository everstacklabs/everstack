const usd = new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    minimumFractionDigits: 2,
    maximumFractionDigits: 6,
})

/** A nonzero model estimate or remaining balance must never read as zero. */
export function usageAmount(amount: number): string {
    if (!Number.isFinite(amount) || amount < 0) return 'Unavailable'
    if (amount > 0 && amount < 0.000001) return '<$0.000001'
    return usd.format(amount)
}
