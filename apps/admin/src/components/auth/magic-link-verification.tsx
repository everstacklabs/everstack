import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Icon } from '@iconify/react'
import { ui } from '@everstack/ui'
import { AuthLayout } from '@/components/layout/auth-layout'
import { EverstackLogo } from '@/components/brand/everstack-logo'
import { useVerifyMagicLink } from '@/hooks/auth'

const { Button, Card, CardHeader, CardTitle, CardDescription, CardContent } = ui

// The magic-link email opens /verify-magic-link#token=... The token rides in
// the fragment so it never reaches a server log or a Referer. It is spent
// only when the user clicks "Continue signing in", never on page load: a
// mail scanner that renders the link cannot use it up, and a link planted by
// someone else cannot silently sign the visitor into that person's account.
function readTokenFromFragment(): string {
    if (typeof window === 'undefined') return ''
    return new URLSearchParams(window.location.hash.slice(1)).get('token') ?? ''
}

export function MagicLinkVerification() {
    const [token] = useState(readTokenFromFragment)
    const verify = useVerifyMagicLink()

    useEffect(() => {
        // Drop the token from the address bar and history straight away,
        // whatever happens next.
        if (window.location.hash) {
            window.history.replaceState(window.history.state, '', window.location.pathname)
        }
    }, [])

    const continueSignIn = () => {
        if (!token || verify.isPending) return
        verify
            .mutateAsync({ token })
            .then(() => window.location.replace('/'))
            .catch(() => undefined)
    }

    const failed = !token || verify.isError

}
