export interface MentionToken {
    /** Index of the '@' character in the text */
    start: number
    /** Index after the filter text */
    end: number
    /** Text typed after '@' (the filter query) */
    filter: string
}

/**
 * Parses a mention token from text at the given cursor position.
 *
 * Rules:
 * - Scans backwards from cursor to find the nearest '@'
 * - Triggers only when '@' is at position 0 or preceded by whitespace
 * - Does not trigger for emails (e.g. `email@test.com` — '@' preceded by non-whitespace)
 * - Returns null if filter contains a space (user finished selecting)
 * - Supports multiple mentions: only the active mention near cursor matters
 */
export function parseMention(text: string, cursor: number): MentionToken | null {
    // Scan backwards from cursor to find '@'
    for (let i = Math.min(cursor, text.length) - 1; i >= 0; i--) {
        const ch = text[i]

        // If we hit a space before finding '@', there's no active mention
        if (ch === ' ' || ch === '\n' || ch === '\t') return null

        if (ch === '@') {
            // '@' must be at start or preceded by whitespace
            if (i > 0) {
                const prev = text[i - 1]
                if (prev !== ' ' && prev !== '\n' && prev !== '\t') return null
            }

            const filter = text.slice(i + 1, cursor)

            // Filter must not contain spaces (user finished selecting)
            if (filter.includes(' ')) return null

            return {
                start: i,
                end: cursor,
                filter,
            }
        }
    }

    return null
}
