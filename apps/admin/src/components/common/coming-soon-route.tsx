import { Hourglass } from 'lucide-react'
import { ListEmpty } from '@/components/layout/shell/list-empty'

type ComingSoonRouteProps = {
    title: string
    description: string
}

/**
 * A page that is planned but not built yet, said in the page's place the way
 * an empty list is: quiet, full width, no card.
 */
export function ComingSoonRoute({ title, description }: ComingSoonRouteProps) {
    return (
        <div className="h-full w-full">
            <ListEmpty
                icon={Hourglass}
                title={title}
                action={<span className="text-xs text-brand-main-400">Coming soon</span>}
            >
                {description}
            </ListEmpty>
        </div>
    )
}
