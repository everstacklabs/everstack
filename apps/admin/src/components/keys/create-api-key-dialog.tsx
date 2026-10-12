import { useState } from 'react'
import { ui, Copy, CheckCircle2, useCopyToClipboard } from '@everstack/ui'
import { ApiKeyType } from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { useApiKeys, useCreateApiKey } from '@/hooks/vault/use-api-keys'
import { toast } from '@everstack/ui/components'
import { reportIfFirstKey } from '@/lib/first-key-event'

const {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
  Button,
  Input,
  Label,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} = ui

interface CreateApiKeyDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function CreateApiKeyDialog({
  open,
  onOpenChange,
}: CreateApiKeyDialogProps) {
  const [name, setName] = useState('')
  const [userId, setUserId] = useState('')
  const [keyType, setKeyType] = useState<ApiKeyType>(ApiKeyType.USER)
  const [createdKey, setCreatedKey] = useState<string | null>(null)
  const [copyToClipboard, clipboardState] = useCopyToClipboard()
  const createApiKeyMutation = useCreateApiKey()
  const listApiKeysQuery = useApiKeys()


  const handleCopy = () => {
    if (!createdKey) {
      toast.error('No API key to copy')
      return
    }
    copyToClipboard(createdKey)

    // Show toast based on clipboard state (will update after promise resolves)
    setTimeout(() => {
      if (clipboardState === true) {
        toast.success('API key copied to clipboard!')
      } else if (clipboardState instanceof Error) {
        toast.error('Failed to copy API key')
      }
    }, 100)
  }

  const handleClose = () => {
    // Reset form
    setName('')
    setUserId('')
    setKeyType(ApiKeyType.USER)
    setCreatedKey(null)
    onOpenChange(false)
    listApiKeysQuery.refetch()
  }

}
