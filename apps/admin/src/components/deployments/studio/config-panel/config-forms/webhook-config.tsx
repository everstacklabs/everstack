import type { WebhookConfig } from '../../types'
import { RequestFields } from './http-request-config'

interface Props { config: WebhookConfig; onChange: (config: WebhookConfig) => void }

export function WebhookConfigForm(props: Props) {
    return <RequestFields {...props} webhook />
}
