/**
 * The voice profile list: one row per cloned voice with its name, provider,
 * model and reference text, a way to hear the reference and test the voice,
 * and a menu. Search and New voice profile sit in the product's tab row;
 * this draws them with the rows, since the list owns the profile sheet.
 */
import { useState, useRef, useCallback, useMemo } from 'react'
import { useVoiceProfiles, useDeleteVoiceProfile } from '@/hooks/deployments/use-voice'
import { useTextToSpeech } from '@/hooks/deployments/use-audio'
import { useStorageConfigs } from '@/hooks/settings/use-storage'
import { getPresignedDownloadURL } from '@/server/storage'
import { useSession } from '@/hooks/auth'
import { FeatureKey } from '@/config/features'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { VoiceProfileSheet } from './voice-profile-sheet'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { Icon } from '@iconify/react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, QuietIconButton, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { Spinner } from '@/components/deployments/sandbox/status-line'
import { replayMask } from '@/lib/replay-privacy'
import type { VoiceCloneProfile } from '@/server/voice'

const { Dialog, DialogContent, DialogTitle, DialogDescription } = ui

const TEST_PHRASE = 'Hello, this is a test of my cloned voice profile.'

export function VoiceProfilesList({ query, onQueryChange }: { query: string; onQueryChange: (value: string) => void }) {
    const navigate = useNavigate()
    const { data: profiles, isLoading, error, refetch } = useVoiceProfiles()
    const { data: storageConfigs, isLoading: storageLoading } = useStorageConfigs()
    const { data: session } = useSession()
    const orgId = session?.user?.organizations?.[0]?.id ?? ''
    const hasStorage = !storageLoading && storageConfigs && storageConfigs.length > 0
    const deleteProfile = useDeleteVoiceProfile()
    const tts = useTextToSpeech()

    const [sheetOpen, setSheetOpen] = useState(false)
    const [editProfile, setEditProfile] = useState<VoiceCloneProfile | null>(null)
    const [deleteTarget, setDeleteTarget] = useState<VoiceCloneProfile | null>(null)
    const [playingId, setPlayingId] = useState<string | null>(null)
    const [playingRefId, setPlayingRefId] = useState<string | null>(null)
    const audioRef = useRef<HTMLAudioElement | null>(null)
    const refAudioRef = useRef<HTMLAudioElement | null>(null)

    const sourceProfiles = profiles ?? []

    const rows = useMemo(() => {
        const term = query.trim().toLowerCase()
        if (!term) return sourceProfiles
        return sourceProfiles.filter(
            (p) => p.name.toLowerCase().includes(term) || (p.description ?? '').toLowerCase().includes(term),
        )
    }, [sourceProfiles, query])

    const handleTest = useCallback(async (profileId: string, profileModel?: string) => {
        if (audioRef.current) {
            audioRef.current.pause()
            audioRef.current = null
        }
        setPlayingId(profileId)
        try {
            const blob = await tts.mutateAsync({
                text: TEST_PHRASE,
                model: profileModel || 'qwen3-tts-vc-2026-01-22',
                voiceCloneProfileId: profileId,
            })
            const url = URL.createObjectURL(blob)
            const audio = new Audio(url)
            audioRef.current = audio
            audio.onended = () => {
                URL.revokeObjectURL(url)
                setPlayingId(null)
                audioRef.current = null
            }
            await audio.play()
        } catch {
            toast.error('Test TTS failed')
            setPlayingId(null)
        }
    }, [tts])

    const handleStopPlaying = useCallback(() => {
        if (audioRef.current) {
            audioRef.current.pause()
            audioRef.current = null
        }
        setPlayingId(null)
    }, [])

    const handlePlayReference = useCallback(async (profileId: string, objectId: string) => {
        if (refAudioRef.current) {
            refAudioRef.current.pause()
            refAudioRef.current = null
        }
        if (playingRefId === profileId) {
            setPlayingRefId(null)
            return
        }
        setPlayingRefId(profileId)
        try {
            const resp = await getPresignedDownloadURL({ tenantId: orgId, objectId })
            if (resp.downloadUrl) {
                const audio = new Audio(resp.downloadUrl)
                refAudioRef.current = audio
                audio.onended = () => {
                    setPlayingRefId(null)
                    refAudioRef.current = null
                }
                await audio.play()
            }
        } catch {
            toast.error('Reference audio playback failed')
            setPlayingRefId(null)
        }
    }, [orgId, playingRefId])

    const handleDelete = async (id: string) => {
        try {
            await deleteProfile.mutateAsync(id)
            setDeleteTarget(null)
            toast.success('Voice profile deleted')
        } catch {
            toast.error('Could not delete the voice profile')
        }
    }

    const handleEdit = useCallback((profile: VoiceCloneProfile) => {
        setEditProfile(profile)
        setSheetOpen(true)
    }, [])

    // Create opens the same sheet with no profile. The page only renders this
    // list when the Voice feature gate lets it through.
    const create = () => {
        setEditProfile(null)
        setSheetOpen(true)
    }

    if (error) {
        return (
            <FeatureGatedError
                error={error}
                onRetry={refetch}
                featureKey={FeatureKey.VOICE}
                featureName="Voice"
                description="Voice cloning, text-to-speech, and speech-to-text capabilities for your agents and workflows."
            />
        )
    }

    const columns: ColumnConfig<VoiceCloneProfile>[] = [
        {
            id: 'name',
            header: 'Name',
            sizing: 'fluid',
            minWidth: 180,
            render: (profile) => (
                <div className="flex min-w-0 items-center gap-2.5">
                    <span className="max-w-[24rem] shrink-0 truncate text-sm font-medium text-brand-main-50 max-xl:max-w-full max-xl:shrink" {...replayMask}>
                        {profile.name}
                    </span>
                    {profile.description && (
                        <span className="hidden min-w-0 truncate text-sm text-brand-main-400 xl:inline" {...replayMask}>
                            {profile.description}
                        </span>
                    )}
                </div>
            ),
        },
        {
            id: 'provider',
            header: 'Provider',
            width: 112,
            minWidth: 88,
            render: (profile) => <span className="truncate text-brand-main-200">{profile.provider}</span>,
        },
        {
            id: 'model',
            header: 'Model',
            width: 216,
            minWidth: 120,
            render: (profile) => <span className="truncate font-mono text-xs text-brand-main-200">{profile.model}</span>,
        },
        {
            id: 'referenceText',
            header: 'Reference text',
            width: 216,
            minWidth: 100,
            render: (profile) => (
                <span className="truncate text-brand-main-400" {...replayMask}>
                    {profile.referenceText || '-'}
                </span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 168,
            minWidth: 140,
            render: (profile) => <span className="truncate text-brand-main-400">{formatTimestamp(profile.createdAt)}</span>,
        },
        {
            id: 'audio',
            header: '',
            width: 72,
            minWidth: 72,
            maxWidth: 72,
            resizable: false,
            render: (profile) => (
                <div className="flex items-center justify-end gap-0.5" data-row-actions>
                    {profile.referenceAudioObjectId && (
                        <QuietIconButton
                            label={playingRefId === profile.id ? 'Stop reference' : 'Play reference audio'}
                            onClick={() => handlePlayReference(profile.id, profile.referenceAudioObjectId)}
                            icon={
                                playingRefId === profile.id ? (
                                    <Icon icon="lucide:square" className="size-3.5 text-warning" />
                                ) : (
                                    <Icon icon="lucide:headphones" className="size-3.5" />
                                )
                            }
                        />
                    )}
                    <QuietIconButton
                        label={playingId === profile.id ? 'Stop' : 'Test voice'}
                        onClick={() => (playingId === profile.id ? handleStopPlaying() : handleTest(profile.id, profile.model))}
                        disabled={tts.isPending && playingId !== profile.id}
                        icon={
                            tts.isPending && playingId === profile.id ? (
                                <Spinner />
                            ) : playingId === profile.id ? (
                                <Icon icon="lucide:square" className="size-3 text-success" />
                            ) : (
                                <Icon icon="lucide:play" className="size-3.5" />
                            )
                        }
                    />
                </div>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 56,
            minWidth: 56,
            maxWidth: 56,
            resizable: false,
            render: (profile) => (
                <div data-row-actions className="flex justify-end">
                    <RowMenu label="Voice profile actions">
                        <RowMenuItem icon="lucide:square-pen" label="Edit" onSelect={() => handleEdit(profile)} />
                        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setDeleteTarget(profile)} />
                    </RowMenu>
                </div>
            ),
        },
    ]

    return (
        <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <PageTabsTrailing>
                {(sourceProfiles.length > 0 || query) && (
                    <ToolbarSearch
                        value={query}
                        onChange={onQueryChange}
                        placeholder="Search voice profiles"
                        label="Search voice profiles"
                        className="max-md:w-28"
                    />
                )}
                {/* Profiles need object storage; until it is set up the empty list
                    offers Configure storage instead, so this waits too. */}
                <PrimaryAction
                    label="New voice profile"
                    className="h-7"
                    disabled={!storageLoading && !hasStorage}
                    onClick={create}
                />
            </PageTabsTrailing>

            {/* Storage warning: profiles keep their reference audio there. */}
            {!storageLoading && !hasStorage && (
                <div className="flex shrink-0 items-center gap-3 border-b border-warning-border bg-warning-surface px-4 py-2.5">
                    <Icon icon="lucide:hard-drive" className="size-4 shrink-0 text-warning" />
                    <p className="text-xs text-warning">
                        Object storage is required for voice profiles.{' '}
                        <Link to="/storage/overview" className="underline">
                            Configure storage
                        </Link>
                    </p>
                </div>
            )}

            {isLoading ? (
                <SkelRows count={5} label="Loading voice profiles" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
            ) : sourceProfiles.length === 0 ? (
                <ListEmpty
                    icon="lucide:mic"
                    title="No voice profiles yet"
                    action={
                        hasStorage ? (
                            <Button onClick={create}>New voice profile</Button>
                        ) : (
                            <Button variant="outline" onClick={() => void navigate({ to: '/storage/overview' })}>
                                Configure storage
                            </Button>
                        )
                    }
                >
                    {hasStorage
                        ? 'A voice profile clones a voice from a short recording, so agents can speak in it.'
                        : 'Voice profiles keep their reference audio in object storage. Configure storage to start creating them.'}
                </ListEmpty>
            ) : rows.length === 0 ? (
                <ListEmpty
                    icon="lucide:search-x"
                    title="No voice profiles match"
                    action={
                        <Button variant="outline" onClick={() => onQueryChange('')}>
                            Show all voice profiles
                        </Button>
                    }
                >
                    Nothing here has those words in its name or description.
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    tableId="deployments.voice"
                    columns={columns}
                    data={rows}
                    rowKey={(profile) => profile.id}
                    rowClassName="min-h-11"
                    minTableWidth="100%"
                    forceLeftAlign
                />
            )}

            <VoiceProfileSheet
                open={sheetOpen}
                onOpenChange={(open) => {
                    setSheetOpen(open)
                    if (!open) setEditProfile(null)
                }}
                profile={editProfile}
            />

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => !open && setDeleteTarget(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete voice profile</DialogTitle>
                    <DialogDescription className="text-brand-main-200">
                        Delete <strong className="font-medium text-brand-main-50" {...replayMask}>{deleteTarget?.name}</strong>? This cannot be undone.
                    </DialogDescription>
                    <div className="mt-4 flex justify-end gap-3">
                        <Button variant="outline" onClick={() => setDeleteTarget(null)} disabled={deleteProfile.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteTarget && handleDelete(deleteTarget.id)}
                            disabled={deleteProfile.isPending}
                        >
                            {deleteProfile.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </div>
    )
}
