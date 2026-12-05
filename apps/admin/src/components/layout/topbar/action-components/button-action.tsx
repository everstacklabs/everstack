import { useCallback, isValidElement } from 'react'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { type ButtonAction as ButtonActionType } from '../types'

interface ButtonActionProps {
    action: ButtonActionType
    onDialogOpen: (open: boolean) => void
}

/** A route's button in the page row; on a phone it folds to an icon (see PrimaryAction). */
export function ButtonAction({ action, onDialogOpen }: ButtonActionProps) {
    const handleClick = useCallback(() => {
        action.onClick(onDialogOpen)()
    }, [action, onDialogOpen])

    // Check if icon is already a React element or a component
    const iconElement = !action.icon
        ? null
        : isValidElement(action.icon)
            ? action.icon
            : (() => { const Icon = action.icon as any; return <Icon size={16} /> })()

    return (
        <PrimaryAction
            label={action.label}
            variant={action.variant}
            onClick={handleClick}
            icon={iconElement ?? undefined}
            className={`flex items-center text-sm gap-1 ${action.className || ''}`}
        >
            {iconElement}
            {action.label}
        </PrimaryAction>
    )
}
