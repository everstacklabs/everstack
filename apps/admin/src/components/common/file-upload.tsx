import { useState, useCallback, useRef } from 'react'
import { getPresignedUploadURL, completeUpload, type GetPresignedUploadURLParams } from '@/server/storage'
import { useSession } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { Icon } from '@iconify/react'

const { Button, Progress } = ui

export interface FileUploadProps {
    purpose: string
    referenceId?: string
    referenceType?: string
    onComplete?: (objectId: string, fileName: string) => void
    onError?: (error: Error) => void
    accept?: string
    maxSizeMb?: number
    className?: string
}

export function FileUpload({
    purpose,
    referenceId,
    referenceType,
    onComplete,
    onError,
    accept,
    maxSizeMb = 50,
    className = '',
}: FileUploadProps) {
    const { data: session } = useSession()
    const orgId = session?.user?.organizations?.[0]?.id ?? ''

    const [isDragging, setIsDragging] = useState(false)
    const [isUploading, setIsUploading] = useState(false)
    const [progress, setProgress] = useState(0)
    const [error, setError] = useState<string | null>(null)
    const [uploadedFile, setUploadedFile] = useState<string | null>(null)
    const fileInputRef = useRef<HTMLInputElement>(null)

    const uploadFile = useCallback(async (file: File) => {
        if (!orgId) {
            setError('No organization context')
            return
        }

        if (file.size > maxSizeMb * 1024 * 1024) {
            setError(`File size exceeds ${maxSizeMb}MB limit`)
            return
        }

        setIsUploading(true)
        setProgress(0)
        setError(null)
        setUploadedFile(null)

        try {
            // Step 1: Get presigned upload URL
            const params: GetPresignedUploadURLParams = {
                tenantId: orgId,
                purpose,
                fileName: file.name,
                contentType: file.type || 'application/octet-stream',
                referenceId,
                referenceType,
            }
            const presigned = await getPresignedUploadURL(params)
            const uploadUrl = (presigned as any).url
            const objectId = (presigned as any).objectId

            if (!uploadUrl || !objectId) {
                throw new Error('Failed to get upload URL')
            }

            setProgress(20)

            // Step 2: Upload file to presigned URL with progress tracking
            await new Promise<void>((resolve, reject) => {
                const xhr = new XMLHttpRequest()
                xhr.open('PUT', uploadUrl, true)
                xhr.setRequestHeader('Content-Type', file.type || 'application/octet-stream')

                xhr.upload.onprogress = (event) => {
                    if (event.lengthComputable) {
                        const percent = 20 + Math.round((event.loaded / event.total) * 60)
                        setProgress(percent)
                    }
                }

                xhr.onload = () => {
                    if (xhr.status >= 200 && xhr.status < 300) {
                        resolve()
                    } else {
                        reject(new Error(`Upload failed with status ${xhr.status}`))
                    }
                }

                xhr.onerror = () => reject(new Error('Upload failed'))
                xhr.send(file)
            })

            setProgress(85)

            // Step 3: Complete upload
            const etag = '' // Server can determine from storage
            await completeUpload({ tenantId: orgId, objectId, etag })

            setProgress(100)
            setUploadedFile(file.name)
            onComplete?.(objectId, file.name)
        } catch (err) {
            const error = err instanceof Error ? err : new Error('Upload failed')
            setError(error.message)
            onError?.(error)
        } finally {
            setIsUploading(false)
        }
    }, [orgId, purpose, referenceId, referenceType, maxSizeMb, onComplete, onError])

    const handleDragOver = useCallback((e: React.DragEvent) => {
        e.preventDefault()
        e.stopPropagation()
        setIsDragging(true)
    }, [])

    const handleDragLeave = useCallback((e: React.DragEvent) => {
        e.preventDefault()
        e.stopPropagation()
        setIsDragging(false)
    }, [])

    const handleDrop = useCallback((e: React.DragEvent) => {
        e.preventDefault()
        e.stopPropagation()
        setIsDragging(false)

        const files = Array.from(e.dataTransfer.files)
        if (files.length > 0) {
            uploadFile(files[0])
        }
    }, [uploadFile])

    const handleFileSelect = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
        const files = e.target.files
        if (files && files.length > 0) {
            uploadFile(files[0])
        }
        // Reset input
        if (fileInputRef.current) {
            fileInputRef.current.value = ''
        }
    }, [uploadFile])

    return (
        <div className={className}>
            <div
                className={`
                    relative border-2 border-dashed rounded-lg p-6 text-center transition-colors cursor-pointer
                    ${isDragging
                        ? 'border-emerald-500 bg-emerald-500/10'
                        : 'border-zinc-700 hover:border-zinc-500 bg-zinc-900/50'
                    }
                    ${isUploading ? 'pointer-events-none opacity-60' : ''}
                `}
                onDragOver={handleDragOver}
                onDragLeave={handleDragLeave}
                onDrop={handleDrop}
                onClick={() => fileInputRef.current?.click()}
            >
                <input
                    ref={fileInputRef}
                    type="file"
                    accept={accept}
                    onChange={handleFileSelect}
                    className="hidden"
                />

                {isUploading ? (
                    <div className="space-y-3">
                        <Icon icon="lucide:upload-cloud" className="h-8 w-8 mx-auto text-emerald-500 animate-pulse" />
                        <p className="text-sm text-zinc-400">Uploading...</p>
                        <Progress value={progress} className="h-2 max-w-[200px] mx-auto" />
                        <p className="text-xs text-zinc-500">{progress}%</p>
                    </div>
                ) : uploadedFile ? (
                    <div className="space-y-2">
                        <Icon icon="lucide:check-circle" className="h-8 w-8 mx-auto text-emerald-500" />
                        <p className="text-sm text-white">{uploadedFile}</p>
                        <p className="text-xs text-zinc-500">Upload complete. Drop another file to replace.</p>
                    </div>
                ) : (
                    <div className="space-y-2">
                        <Icon icon="lucide:upload-cloud" className="h-8 w-8 mx-auto text-zinc-500" />
                        <p className="text-sm text-zinc-400">
                            Drag and drop a file here, or click to browse
                        </p>
                        <p className="text-xs text-zinc-600">
                            Max {maxSizeMb}MB{accept ? ` (${accept})` : ''}
                        </p>
                    </div>
                )}
            </div>

            {error && (
                <div className="mt-2 rounded border border-red-500/20 bg-red-500/10 p-2 text-sm text-red-400">
                    {error}
                </div>
            )}
        </div>
    )
}
