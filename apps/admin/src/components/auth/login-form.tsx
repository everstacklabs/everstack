import { SlidingTabsList } from '@/components/layout/shell/sliding-tabs'
import { useState } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { useLogin, useRequestMagicLink } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { EverstackLogo } from '@/components/brand/everstack-logo'

const { Button, Card, CardHeader, CardTitle, CardDescription, CardContent, Input, Label, Tabs, TabsContent, TabsTrigger } = ui

export interface LoginFormProps {
    onSuccess?: () => void
}

export function LoginForm({ onSuccess }: LoginFormProps) {
    const [email, setEmail] = useState('')
    const [password, setPassword] = useState('')
    const [magicLinkEmail, setMagicLinkEmail] = useState('')
    const [activeTab, setActiveTab] = useState<'password' | 'magic-link'>('password')
    const [magicLinkSent, setMagicLinkSent] = useState(false)

    const loginMutation = useLogin()
    const magicLinkMutation = useRequestMagicLink()

    const handlePasswordLogin = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await loginMutation.mutateAsync({ email, password })
            if (onSuccess) {
                onSuccess()
            } else {
                window.location.href = '/'
            }
        } catch (error) {
            // Error is handled by the mutation
        }
    }

    const handleMagicLink = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await magicLinkMutation.mutateAsync({ email: magicLinkEmail })
            setMagicLinkSent(true)
        } catch (error) {
            // Error is handled by the mutation
        }
    }

    const error = loginMutation.error || magicLinkMutation.error
    const isLoading = loginMutation.isPending || magicLinkMutation.isPending

}
