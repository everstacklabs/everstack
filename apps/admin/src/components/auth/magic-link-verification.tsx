import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Icon } from '@iconify/react'
import { ui } from '@everstack/ui'
import { AuthLayout } from '@/components/layout/auth-layout'
import { EverstackLogo } from '@/components/brand/everstack-logo'
import { useVerifyMagicLink } from '@/hooks/auth'


// The magic-link email opens /verify-magic-link#token=... The token rides in
// the fragment so it never reaches a server log or a Referer, and it is only
// spent when this page runs, so a mail scanner that fetches the link cannot
// use it up.
function readTokenFromFragment(): string {
    if (typeof window === 'undefined') return ''
    return new URLSearchParams(window.location.hash.slice(1)).get('token') ?? ''
}

export function MagicLinkVerification() {
    const [token] = useState(readTokenFromFragment)
    const started = useRef(false)
    const verify = useVerifyMagicLink()

    useEffect(() => {
        // Drop the token from the address bar and history before anything
        // else, whatever the outcome.
        if (window.location.hash) {
            window.history.replaceState(window.history.state, '', window.location.pathname)
        }
        if (!token || started.current) return
        started.current = true
        verify
            .mutateAsync({ token })
            .then(() => window.location.replace('/'))
            .catch(() => undefined)
    }, [token, verify])

    const failed = !token || verify.isError

}
