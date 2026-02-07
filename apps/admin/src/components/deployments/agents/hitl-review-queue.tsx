import { usePendingReviews, useSubmitReview } from '@/hooks/deployments/use-agents'
import type { ApprovalReview } from '@/server/agents'
import { ApprovalAction } from '@/server/agents'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { Loader } from '@everstack/ui/components'

const { Button, Card, CardContent, CardHeader } = ui

export function HitlReviewQueue() {
    const { data: reviews = [], isLoading, error } = usePendingReviews()
    const submitMutation = useSubmitReview()

    const handleApprove = async (reviewId: string) => {
        try {
            await submitMutation.mutateAsync({
                reviewId,
                action: ApprovalAction.APPROVE,
            })
            toast.success('Review approved')
        } catch {
            toast.error('Failed to approve review')
        }
    }

    const handleDeny = async (reviewId: string) => {
        try {
            await submitMutation.mutateAsync({
                reviewId,
                action: ApprovalAction.DENY,
                reason: 'Denied by reviewer',
            })
            toast.success('Review denied')
        } catch {
            toast.error('Failed to deny review')
        }
    }

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading reviews..." />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex-1 flex items-center justify-center text-red-400">
                Error loading reviews: {error.message}
            </div>
        )
    }

    if (reviews.length === 0) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/50">
                No pending reviews
            </div>
        )
    }

    return (
        <div className="flex-1 overflow-y-auto space-y-3 p-4">
            {reviews.map((review) => (
                <ReviewCard
                    key={review.id}
                    review={review}
                    onApprove={() => handleApprove(review.id)}
                    onDeny={() => handleDeny(review.id)}
                    isPending={submitMutation.isPending}
                />
            ))}
        </div>
    )
}

interface ReviewCardProps {
    review: ApprovalReview
    onApprove: () => void
    onDeny: () => void
    isPending: boolean
}

function ReviewCard({ review, onApprove, onDeny, isPending }: ReviewCardProps) {
    return (
        <Card className="border-brand-main-800/50 bg-brand-main-900/50">
            <CardHeader className="pb-2 flex flex-row items-center justify-between gap-2 space-y-0">
                <div className="flex items-center gap-2">
                    <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-brand-secondary-700/25 text-brand-secondary-300">
                        Pending
                    </span>
                    <span className="text-xs text-white/50 font-mono">
                        {review.id.slice(0, 12)}...
                    </span>
                </div>
                <span className="text-xs text-white/40">
                    Turn {review.turnNumber}
                </span>
            </CardHeader>
            <CardContent className="space-y-3 pt-0">
                <div className="text-xs text-white/50 flex gap-4">
                    <span>Session: <span className="font-mono">{review.sessionId.slice(0, 12)}...</span></span>
                    <span>Agent: <span className="font-mono">{review.agentId.slice(0, 12)}...</span></span>
                </div>

                {review.toolCalls.length > 0 && (
                    <div className="space-y-1">
                        <div className="text-[10px] uppercase tracking-wider text-white/40">Pending Tool Calls</div>
                        {review.toolCalls.map((tc) => (
                            <div key={tc.toolCallId} className="rounded-md bg-brand-main-800/30 p-2 text-xs">
                                <span className="font-mono text-purple-400">{tc.toolName}</span>
                                <pre className="text-white/50 mt-1 overflow-x-auto whitespace-pre-wrap break-all">
                                    {(() => {
                                        try {
                                            return JSON.stringify(JSON.parse(tc.toolArgs), null, 2)
                                        } catch {
                                            return tc.toolArgs
                                        }
                                    })()}
                                </pre>
                            </div>
                        ))}
                    </div>
                )}

                {review.expiresAt && (
                    <div className="text-[10px] text-white/40">
                        Expires: {formatTimestamp(review.expiresAt)}
                    </div>
                )}

                <div className="flex items-center gap-2 pt-1">
                    <Button
                        size="sm"
                        variant="default"
                        onClick={onApprove}
                        disabled={isPending}
                        className="text-xs"
                    >
                        Approve
                    </Button>
                    <Button
                        size="sm"
                        variant="destructive"
                        className="text-xs bg-destructive/60 hover:bg-destructive/90"
                        onClick={onDeny}
                        disabled={isPending}
                    >
                        Deny
                    </Button>
                </div>
            </CardContent>
        </Card>
    )
}
