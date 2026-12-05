/**
 * Addresses on an alert email target.
 *
 * The server only trims and counts them (`internal/alerts/email_policy.go`),
 * so this is the one place an address is checked for shape. It stays
 * permissive on purpose: plus addressing, subdomains and long TLDs are all
 * fine, only things that cannot be an address are refused.
 */

/** Addresses per email target on every plan; Starter is capped lower by the server. */
export const MAX_EMAIL_RECIPIENTS = 10

const ADDRESS = /^[^\s@,;<>()[\]"]+@[^\s@,;<>()[\]"]+\.[^\s@,;<>()[\]".]{2,}$/

/** Whether a single trimmed string looks like an email address. */
export function isEmailAddress(value: string): boolean {
    const v = value.trim()
    if (v.length > 254) return false
    if (!ADDRESS.test(v)) return false
    const [local, domain] = v.split('@') as [string, string]
    if (local.length > 64) return false
    return !domain.split('.').some(label => label === '' || label.startsWith('-') || label.endsWith('-'))
}

/** Splits typed or pasted text into candidate addresses. */
export function splitAddresses(text: string): string[] {
    return text
        .split(/[\s,;]+/)
        .map(s => s.trim().replace(/^<|>$/g, ''))
        .filter(Boolean)
}

export type AddResult = {
    /** The list after adding every valid, new address that fits. */
    addresses: string[]
    /** Entries that are not addresses, left for the user to fix. */
    invalid: string[]
    /** Valid entries dropped because the list was full. */
    overflow: string[]
}

/**
 * Adds typed or pasted text to an address list. Duplicates (ignoring case)
 * are dropped silently; the list never grows past `max`.
 */
export function addAddresses(current: string[], text: string, max = MAX_EMAIL_RECIPIENTS): AddResult {
    const addresses = [...current]
    const seen = new Set(current.map(a => a.toLowerCase()))
    const invalid: string[] = []
    const overflow: string[] = []
    for (const candidate of splitAddresses(text)) {
        if (!isEmailAddress(candidate)) {
            invalid.push(candidate)
            continue
        }
        const key = candidate.toLowerCase()
        if (seen.has(key)) continue
        if (addresses.length >= max) {
            overflow.push(candidate)
            continue
        }
        seen.add(key)
        addresses.push(candidate)
    }
    return { addresses, invalid, overflow }
}

/** The first address and how many more, for a one-line summary. */
export function summarizeAddresses(addresses: readonly string[]): { first: string; more: number } | null {
    const shown = addresses.map(a => a.trim()).filter(Boolean)
    if (shown.length === 0) return null
    return { first: shown[0]!, more: shown.length - 1 }
}
