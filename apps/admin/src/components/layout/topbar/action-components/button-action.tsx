import { useCallback } from 'react'
import { ui } from '@everstack/ui'
import { type ButtonAction as ButtonActionType } from '../types'

const { Button } = ui

interface ButtonActionProps {
    action: ButtonActionType
    onDialogOpen: (open: boolean) => void
}

export function ButtonAction({ action, onDialogOpen }: ButtonActionProps) {
    const IconComponent = action.icon

    const handleClick = useCallback(() => {
        action.onClick(onDialogOpen)()
    }, [action, onDialogOpen])

    return (
        <Button
            variant={action.variant}
            onClick={handleClick}
            className={`flex items-center gap-2 ${action.className || ''}`}
        >
            <IconComponent size={16} />
            {action.label}
        </Button>
    )
}
