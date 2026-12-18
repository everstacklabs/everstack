import type { ReactNode } from 'react'
import { Icon } from '@iconify/react'
import { EverstackLogo } from '@/components/brand/everstack-logo'

export interface AuthLayoutProps {
    children: ReactNode
}

/**
 * The one layout for every sign-in, registration, invitation and device page
 * on the instance console. It matches the cloud console's auth shell.
 *
 * The form column follows the app theme, so a light-theme user never crosses
 * from a dark page to a white one mid-flow. From the `lg` breakpoint the
 * Everstack artwork sits beside it in a rounded frame; below that the page is
 * the form alone.
 *
 * Links here are plain anchors on purpose: the shell renders on pages that
 * are tested outside the router's context.
 */
export function AuthLayout({ children }: AuthLayoutProps) {
    return (
        <div className="grid min-h-svh bg-brand-main-950 text-brand-main-50 lg:grid-cols-2">
            <div className="flex min-w-0 flex-col">
                <header className="px-4 pt-5 sm:px-6 sm:pt-6">
                    <a
                        href="/"
                        className="inline-flex rounded-md outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] focus-visible:ring-offset-4 focus-visible:ring-offset-brand-main-950"
                        aria-label="Everstack home"
                    >
                        <EverstackLogo variant="wordmark" size="md" label="" />
                    </a>
                </header>

                <main className="flex flex-1 items-start px-4 py-8 sm:items-center sm:px-6 sm:py-10">
                    <div className="mx-auto grid w-full max-w-100 gap-5">{children}</div>
                </main>

                <footer className="px-4 py-5 text-center text-xs leading-5 text-brand-main-200 sm:p-6">
                    Powered by{' '}
                    <a
                        href="https://everstack.ai"
                        target="_blank"
                        rel="noopener noreferrer"
                        className="font-medium text-brand-main-100 underline-offset-4 hover:underline"
                    >
                        Everstack
                    </a>
                </footer>
            </div>

            <AuthArtwork />
        </div>
    )
}

/**
 * The brand picture, framed. Dark mode shows the night-time photo, whose
 * inside keeps the dark palette (`.everstack-auth` re-declares the dark
 * ramps). Light mode shows the drawn stack of towers on a lilac field.
 */
function AuthArtwork() {
    return (
        <aside className="sticky top-0 hidden h-svh py-3 pr-3 lg:block" aria-hidden="true">
            <div className="relative h-full overflow-hidden rounded-lg border border-brand-main-600 light:rounded-xl light:border-brand-secondary-200">
                <div className="everstack-auth absolute inset-0 bg-brand-main-950 light:hidden">
                    <img
                        src="/images/auth/everstack-auth-operator-control-v4.jpg"
                        alt=""
                        className="absolute inset-0 size-full object-cover object-center"
                    />
                    <div className="absolute inset-x-0 bottom-0 h-1/2 bg-gradient-to-t from-brand-main-950/90 to-transparent" />
                    <div className="absolute inset-x-7 bottom-7">
                        <p className="text-xl font-semibold tracking-tight text-brand-main-50">Ship AI on your terms.</p>
                        <p className="mt-1.5 text-sm text-brand-main-100">
                            Gateway, agents, sandboxes and traces in one place.
                        </p>
                    </div>
                </div>
                <div className="absolute inset-0 hidden flex-col bg-brand-secondary-100 light:flex">
                    <div className="px-10 pt-12">
                        <p className="font-head text-4xl font-semibold leading-none tracking-tight text-brand-main-50">
                            Ship AI on your terms.
                        </p>
                        <p className="mt-3 text-base text-brand-main-300">
                            Gateway, agents, sandboxes and traces in one place.
                        </p>
                    </div>
                    <img
                        src="/images/auth/everstack-auth-stacks-v1.webp"
                        srcSet="/images/auth/everstack-auth-stacks-v1.webp 900w, /images/auth/everstack-auth-stacks-v1-2x.webp 1800w"
                        sizes="50vw"
                        alt=""
                        className="mt-auto w-full object-contain object-bottom px-6"
                    />
                </div>
            </div>
        </aside>
    )
}

/** The single loading state for auth pages. */
export function AuthLoadingScreen({ label = 'Checking your session' }: { label?: string }) {
    return (
        <div className="flex min-h-svh items-center justify-center bg-brand-main-950 text-brand-main-50">
            <div className="flex flex-col items-center gap-4">
                <EverstackLogo />
                <div role="status" className="flex items-center gap-2 text-sm text-brand-main-200">
                    <Icon
                        icon="lucide:loader-circle"
                        className="size-4 animate-spin motion-reduce:animate-none"
                        aria-hidden="true"
                    />
                    {label}
                </div>
            </div>
        </div>
    )
}
