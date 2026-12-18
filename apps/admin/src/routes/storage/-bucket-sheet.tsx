import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { useConfigureStorage, useUpdateStorageConfig } from '@/hooks/settings/use-storage'
import { StorageProvider, type StorageConfig } from '@/server/storage'
import { replayMask } from '@/lib/replay-privacy'

const {
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetDescription,
    SheetBody,
    Input,
    Label,
    Select,
    SelectTrigger,
    SelectContent,
    SelectItem,
    SelectValue,
} = ui
export const providerNames: Record<number, string> = {
    [StorageProvider.S3]: 'Amazon S3',
    [StorageProvider.GCS]: 'Google Cloud Storage',
    [StorageProvider.MINIO]: 'MinIO',
    [StorageProvider.R2]: 'Cloudflare R2',
    [StorageProvider.EVERSTACK]: 'Everstack Storage',
}

export function BucketSheet({ config, close }: { config?: StorageConfig; close: () => void }) {
    const create = useConfigureStorage()
    const edit = useUpdateStorageConfig()
    const mutation = config ? edit : create
    const [provider, setProvider] = useState(config?.provider ?? StorageProvider.S3)
    const [bucket, setBucket] = useState(config?.bucket ?? '')
    const [region, setRegion] = useState(config?.region ?? '')
    const [endpoint, setEndpoint] = useState(config?.endpoint ?? '')
    const [prefix, setPrefix] = useState(config?.pathPrefix ?? '')
    const [access, setAccess] = useState('')
    const [secret, setSecret] = useState('')
    const needKeys = !config || !!access || !!secret
    const keysReady = !!access.trim() && !!secret.trim()
    const valid = bucket.trim() && (!needKeys || keysReady)
    const save = async () => {
        if (!valid || mutation.isPending || config?.systemManaged) return
        const keys = keysReady ? { accessKeyId: access.trim(), secretAccessKey: secret } : {}
        const fields = {
            bucket: bucket.trim(),
            region: region.trim(),
            endpoint: endpoint.trim(),
            pathPrefix: prefix.trim(),
        }
        try {
            if (config) {
                // Empty strings clear optional fields. Unchanged credentials stay on the server.
                const changed = Object.fromEntries(
                    Object.entries(fields).filter(([k, v]) => config[k as keyof typeof fields] !== v),
                )
                await edit.mutateAsync({ id: config.id, ...changed, ...keys })
            } else {
                await create.mutateAsync({ provider, ...fields, ...keys })
            }
            toast.success(config ? 'Bucket updated' : 'Bucket connected')
            close()
        } catch {
            /* Keep the draft and show a credential-safe error below. */
        }
    }
    return (
        <Sheet
            open
            onOpenChange={(v) => {
                if (!v && !mutation.isPending) close()
            }}
        >
            <SheetContent side="right" className="w-full sm:max-w-lg" {...replayMask}>
                <SheetHeader>
                    <SheetTitle>{config ? 'Edit bucket' : 'Connect a bucket'}</SheetTitle>
                    <SheetDescription>Everstack checks the connection before saving it.</SheetDescription>
                </SheetHeader>
                <SheetBody>
                    <form
                        className="space-y-4 py-4"
                        onSubmit={(e) => {
                            e.preventDefault()
                            void save()
                        }}
                    >
                        <div className="space-y-2">
                            <Label htmlFor="bucket-provider">Provider</Label>
                            <Select
                                disabled={!!config}
                                value={String(provider)}
                                onValueChange={(v) => {
                                    setProvider(Number(v))
                                    setAccess('')
                                    setSecret('')
                                    setEndpoint('')
                                    setRegion('')
                                }}
                            >
                                <SelectTrigger id="bucket-provider">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {Object.entries(providerNames)
                                        .filter(([id]) => Number(id) !== StorageProvider.EVERSTACK)
                                        .map(([id, label]) => (
                                            <SelectItem key={id} value={id}>
                                                {label}
                                            </SelectItem>
                                        ))}
                                </SelectContent>
                            </Select>
                        </div>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            <Label className="grid gap-2">
                                Bucket name
                                <Input required value={bucket} onChange={(e) => setBucket(e.target.value)} />
                            </Label>
                            <Label className="grid gap-2">
                                Region
                                <Input
                                    placeholder={provider === StorageProvider.R2 ? 'auto' : 'us-east-1'}
                                    value={region}
                                    onChange={(e) => setRegion(e.target.value)}
                                />
                            </Label>
                        </div>
                        <Label className="grid gap-2">
                            Endpoint
                            <Input
                                type="url"
                                placeholder={
                                    provider === StorageProvider.R2
                                        ? 'https://<account>.r2.cloudflarestorage.com'
                                        : 'Provider default'
                                }
                                value={endpoint}
                                onChange={(e) => setEndpoint(e.target.value)}
                            />
                        </Label>
                        <Label className="grid gap-2">
                            Path prefix
                            <Input
                                placeholder="Optional, e.g. datasets/"
                                value={prefix}
                                onChange={(e) => setPrefix(e.target.value)}
                            />
                        </Label>
                        <fieldset className="space-y-3 border-t border-[var(--es-edge)] pt-4">
                            <h3 className="text-sm font-medium">{config ? 'Replace credentials' : 'Credentials'}</h3>
                            {config && (
                                <p className="text-xs text-brand-main-300">
                                    Leave both fields blank to keep the saved keys.
                                </p>
                            )}
                            <Label className="grid gap-2">
                                Access key ID
                                <Input
                                    type="password"
                                    autoComplete="new-password"
                                    required={needKeys}
                                    value={access}
                                    onChange={(e) => setAccess(e.target.value)}
                                />
                            </Label>
                            <Label className="grid gap-2">
                                Secret access key
                                <Input
                                    type="password"
                                    autoComplete="new-password"
                                    required={needKeys}
                                    value={secret}
                                    onChange={(e) => setSecret(e.target.value)}
                                />
                            </Label>
                        </fieldset>
                        {mutation.isError && (
                            <p role="alert" className="text-sm text-danger">
                                Could not save the connection. Check the bucket, endpoint and credentials, then try
                                again.
                            </p>
                        )}
                        <div className="flex justify-end gap-2">
                            <Button type="button" variant="outline" disabled={mutation.isPending} onClick={close}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={!valid || mutation.isPending}>
                                {mutation.isPending ? 'Saving…' : config ? 'Save changes' : 'Connect bucket'}
                            </Button>
                        </div>
                    </form>
                </SheetBody>
            </SheetContent>
        </Sheet>
    )
}
