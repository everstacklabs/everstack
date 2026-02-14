import { useState, useEffect, useRef, forwardRef, useImperativeHandle, useCallback, useMemo } from 'react'
import { Folder, File, ChevronRight, Loader2, AlertTriangle, Search } from 'lucide-react'
import { useSandboxFiles, useSandboxFileSearch } from '@/hooks/deployments/use-sandbox'

export interface FileMentionDropdownHandle {
    handleKey: (key: string) => void
}

interface FileMentionDropdownProps {
    sessionId: string
    isOpen: boolean
    filter: string
    onSelect: (path: string) => void
    onClose: () => void
}

export const FileMentionDropdown = forwardRef<FileMentionDropdownHandle, FileMentionDropdownProps>(
    function FileMentionDropdown({ sessionId, isOpen, filter, onSelect, onClose }, ref) {
        const [currentDir, setCurrentDir] = useState('/repo')
        const [selectedIndex, setSelectedIndex] = useState(0)
        const [triedRepo, setTriedRepo] = useState(false)
        const [searchRoot, setSearchRoot] = useState('/repo')
        const listRef = useRef<HTMLDivElement>(null)

        const isSearchMode = filter.length > 0

        // Directory browsing mode (no filter)
        const { data: files, isLoading: isBrowseLoading, error: browseError } = useSandboxFiles(
            sessionId, currentDir, isOpen && !isSearchMode
        )

        // Recursive search mode (filter typed)
        const { data: searchResults, isLoading: isSearchLoading, error: searchError } = useSandboxFileSearch(
            sessionId, filter, searchRoot, isOpen && isSearchMode
        )

        // Fallback: if /repo fails, try /workspace once
        useEffect(() => {
            if (browseError && currentDir === '/repo' && !triedRepo) {
                setTriedRepo(true)
                setCurrentDir('/workspace')
                setSearchRoot('/workspace')
            }
        }, [browseError, currentDir, triedRepo])

        // Also fallback search root if search fails
        useEffect(() => {
            if (searchError && searchRoot === '/repo' && triedRepo) {
                setSearchRoot('/workspace')
            }
        }, [searchError, searchRoot, triedRepo])

        // Sort browse results: directories first, then files, alphabetical within each group
        const browseFiles = useMemo(() => {
            return (files ?? []).slice().sort((a, b) => {
                if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
                return a.name.localeCompare(b.name)
            })
        }, [files])

        // Sort search results: files first (more useful), then directories
        const searchFiles = useMemo(() => {
            return (searchResults ?? []).slice().sort((a, b) => {
                if (a.isDir !== b.isDir) return a.isDir ? 1 : -1
                return a.name.localeCompare(b.name)
            })
        }, [searchResults])

        const displayFiles = isSearchMode ? searchFiles : browseFiles
        const isLoading = isSearchMode ? isSearchLoading : isBrowseLoading
        const error = isSearchMode ? searchError : browseError

        // Reset selection when filter or directory changes
        useEffect(() => {
            setSelectedIndex(0)
        }, [filter, currentDir])

        // Scroll selected item into view
        useEffect(() => {
            if (!listRef.current) return
            const selected = listRef.current.children[selectedIndex] as HTMLElement | undefined
            selected?.scrollIntoView({ block: 'nearest' })
        }, [selectedIndex])

        const navigateUp = useCallback(() => {
            if (currentDir === '/repo' || currentDir === '/workspace') return
            const parent = currentDir.replace(/\/[^/]+$/, '') || '/'
            // Ensure we stay within allowed roots
            if (parent.startsWith('/repo') || parent.startsWith('/workspace')) {
                setCurrentDir(parent)
            }
        }, [currentDir])

        const selectItem = useCallback(
            (index: number) => {
                const item = displayFiles[index]
                if (!item) return
                if (item.isDir && !isSearchMode) {
                    setCurrentDir(item.path)
                } else {
                    onSelect(item.path)
                }
            },
            [displayFiles, isSearchMode, onSelect]
        )

        useImperativeHandle(ref, () => ({
            handleKey(key: string) {
                switch (key) {
                    case 'ArrowDown':
                        setSelectedIndex((prev) => Math.min(prev + 1, displayFiles.length - 1))
                        break
                    case 'ArrowUp':
                        setSelectedIndex((prev) => Math.max(prev - 1, 0))
                        break
                    case 'Enter':
                    case 'Tab':
                        selectItem(selectedIndex)
                        break
                    case 'Escape':
                        onClose()
                        break
                    case 'Backspace':
                        if (!filter) navigateUp()
                        break
                }
            },
        }))

        if (!isOpen) return null

        // Build breadcrumb segments for browse mode
        const segments = currentDir.split('/').filter(Boolean)

        // Compute relative path for display in search mode
        const getRelativePath = (fullPath: string) => {
            const root = searchRoot + '/'
            return fullPath.startsWith(root) ? fullPath.slice(root.length) : fullPath
        }

        return (
            <div className="absolute bottom-full left-0 right-0 mb-1 z-50 bg-brand-main-900 border border-brand-main-600 rounded-lg shadow-xl overflow-hidden">
                {/* Header: breadcrumb in browse mode, search indicator in search mode */}
                {isSearchMode ? (
                    <div className="flex items-center gap-1.5 px-3 py-1.5 border-b border-brand-main-700/50 text-[11px] text-white/40">
                        <Search className="w-3 h-3" />
                        <span>Searching for &quot;{filter}&quot;</span>
                        {isLoading && <Loader2 className="w-3 h-3 animate-spin ml-auto" />}
                    </div>
                ) : (
                    <div className="flex items-center gap-1 px-3 py-1.5 border-b border-brand-main-700/50 text-[11px] text-white/40 overflow-x-auto">
                        <button
                            type="button"
                            onClick={() => setCurrentDir('/' + segments[0])}
                            className="hover:text-white/70 transition-colors shrink-0"
                        >
                            /
                        </button>
                        {segments.map((seg, i) => {
                            const segPath = '/' + segments.slice(0, i + 1).join('/')
                            const isLast = i === segments.length - 1
                            return (
                                <span key={segPath} className="flex items-center gap-1 shrink-0">
                                    <ChevronRight className="w-3 h-3 text-white/20" />
                                    {isLast ? (
                                        <span className="text-white/60">{seg}</span>
                                    ) : (
                                        <button
                                            type="button"
                                            onClick={() => setCurrentDir(segPath)}
                                            className="hover:text-white/70 transition-colors"
                                        >
                                            {seg}
                                        </button>
                                    )}
                                </span>
                            )
                        })}
                    </div>
                )}

                {/* File list */}
                <div ref={listRef} className="max-h-[280px] overflow-y-auto">
                    {isLoading && displayFiles.length === 0 && (
                        <div className="flex items-center justify-center gap-2 py-6 text-white/30">
                            <Loader2 className="w-4 h-4 animate-spin" />
                            <span className="text-xs">{isSearchMode ? 'Searching...' : 'Loading files...'}</span>
                        </div>
                    )}

                    {error && (isSearchMode || triedRepo) && (
                        <div className="flex items-center gap-2 px-3 py-4 text-white/40">
                            <AlertTriangle className="w-4 h-4 text-yellow-500/60 shrink-0" />
                            <span className="text-xs">No sandbox available</span>
                        </div>
                    )}

                    {!isLoading && !error && displayFiles.length === 0 && (
                        <div className="px-3 py-4 text-xs text-white/30 text-center">
                            {isSearchMode ? 'No matching files' : 'Empty directory'}
                        </div>
                    )}

                    {displayFiles.map((file, i) => (
                        <button
                            key={file.path}
                            type="button"
                            onClick={() => selectItem(i)}
                            onMouseEnter={() => setSelectedIndex(i)}
                            className={`flex items-center gap-2 w-full px-3 py-1.5 text-left text-sm transition-colors ${
                                i === selectedIndex ? 'bg-brand-main-700/50' : 'hover:bg-brand-main-800/50'
                            }`}
                        >
                            {file.isDir ? (
                                <Folder className="w-3.5 h-3.5 text-blue-400/70 shrink-0" />
                            ) : (
                                <File className="w-3.5 h-3.5 text-white/30 shrink-0" />
                            )}
                            {isSearchMode ? (
                                <span className="text-white/80 truncate text-xs">
                                    <span className="text-white/40">{getRelativePath(file.path).replace(file.name, '')}</span>
                                    {file.name}
                                </span>
                            ) : (
                                <span className="text-white/80 truncate text-xs">{file.name}</span>
                            )}
                            {file.isDir && !isSearchMode && (
                                <ChevronRight className="w-3 h-3 text-white/20 ml-auto shrink-0" />
                            )}
                        </button>
                    ))}
                </div>
            </div>
        )
    }
)
