import { type Event } from '@everstack/proto/everstack/events/v1/events_service_pb'
import { Maximize2, ui } from '@everstack/ui';
import { JsonBlock } from '@everstack/ui/components';
import { useState } from 'react';
import { transformEventForUser, getEventTypeLabel, isEventVisibleToUser, formatTimestamp } from '@/lib/event-transform';

export const EventsTable = ({ pageEvents }: { pageEvents: Event[] }) => {
    const { Table, TableHeader, TableHead, TableRow, TableCell, TableBody, Dialog, DialogContent, DialogTitle, Badge } = ui;
    const [isExpanded, setIsExpanded] = useState(false);
    const [currentRowId, setCurrentRowId] = useState<string | null>(null);

    // Filter and transform events for user display
    const userEvents = pageEvents
        .filter(event => isEventVisibleToUser(event.type))
        .map(event => ({
            original: event,
            transformed: transformEventForUser(event)
        }));
    const formatPayload = (payload: number[] | Uint8Array) => {
        if (!payload || payload.length === 0) {
            return '-';
        }

        // If payload is already Uint8Array, use directly, otherwise convert
        const bytes = payload instanceof Uint8Array ? payload : new Uint8Array(payload);

        // First decode bytes into string
        let decoded = new TextDecoder().decode(bytes);

        // If decoded looks like a JSON array of numbers (e.g. "[123,34,...]")
        // it represents raw bytes serialized as numbers. Convert back to bytes and decode again.
        const trimmed = decoded.trim();
        if (/^\[\s*\d+(?:\s*,\s*\d+)*\s*\]$/.test(trimmed)) {
            try {
                const arr: number[] = JSON.parse(trimmed);
                decoded = new TextDecoder().decode(new Uint8Array(arr));
            } catch {
                // ignore and keep original decoded
                console.error('Failed to parse as JSON:', decoded);
            }
        }

        // Now try to parse the (possibly re-decoded) JSON string
        try {
            const obj = JSON.parse(decoded);
            return JSON.stringify(obj); // single line for horizontal scrolling
        } catch {
            return decoded; // fallback: show raw string
        }
    };

    const handleDialogClose = () => {
        setIsExpanded(false);
    };

    const handleMouseLeave = () => {
        if (currentRowId && !isExpanded) {
            setCurrentRowId(null);
        }
    };

    return (
        <>
            <Table className='w-full h-full flex flex-col min-w-max min-h-0'>
                <TableHeader className='flex-shrink-0 w-full bg-brand-main-950'>
                    <TableRow className='flex w-full border-b border-brand-main-600 hover:bg-transparent'>
                        <TableHead className='px-4 flex items-center font-medium text-white/90 bg-brand-main-950 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '200px', width: '150px' }}>
                            Type
                        </TableHead>
                        <TableHead className='px-4 flex items-center font-medium overflow-clip text-white/90 bg-brand-main-950 [&:has([role=checkbox])]:pr-0 flex-1 shrink-0' style={{ minWidth: '300px', width: '300px' }}>
                            Payload
                        </TableHead>
                        <TableHead className='px-4 flex items-center font-medium text-white/90 bg-brand-main-950 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '190px', width: '190px' }}>
                            Created At
                        </TableHead>
                        <TableHead className='px-4 flex items-center font-medium text-white/90 bg-brand-main-950 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '150px', width: '150px' }}>
                            Payload Size
                        </TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody
                    className='flex-1 flex flex-col w-full overflow-auto min-h-0'
                >
                    {pageEvents.length === 0 ? (
                        <TableRow className='flex w-full border-b border-brand-main-500'>
                            <TableCell colSpan={4} className='flex-1 h-24 flex items-center justify-center text-white/70'>
                                No events found.
                            </TableCell>
                        </TableRow>
                    ) : (
                        pageEvents.map((event) => (
                            <TableRow
                                key={event.id}
                                className='flex w-full border-b border-white/5 py-1'
                            >
                                <TableCell className='px-4 flex items-center text-white/90 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '200px', width: '150px' }}>
                                    <span className='break-words'>{event.type}</span>
                                </TableCell>
                                <TableCell className='px-4 flex-1 items-start overflow-auto scrollbar-hide text-white/90 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: 'auto', width: '300px' }} onMouseEnter={() => {
                                    setCurrentRowId(event.id);
                                }} onMouseLeave={handleMouseLeave}>
                                    <div className=' flex justify-between items-center'>
                                        <pre className='whitespace-nowrap py-0.5 w-[95%] overflow-hidden overflow-ellipsis font-mono text-xs'>{formatPayload(event.payload)}</pre>
                                        {currentRowId === event.id && <button
                                            type='button'
                                            aria-label='Expand payload'
                                            className='rounded p-0.5 hover:bg-white hover:text-brand-main-950 cursor-pointer'
                                            onClick={(e) => {
                                                e.stopPropagation();
                                                setCurrentRowId(event.id);
                                                setIsExpanded(true);
                                            }}
                                        >
                                            <Maximize2 size={14} />
                                        </button>}
                                    </div>
                                </TableCell>
                                <TableCell className='px-4 flex items-center text-white/70 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '190px', width: '190px' }}>
                                    <span className='break-words'>{event.createdAt}</span>
                                </TableCell>
                                <TableCell className='px-4 flex items-center text-white/90 [&:has([role=checkbox])]:pr-0 shrink-0' style={{ minWidth: '140px', width: '140px' }}>
                                    {event.payloadSizeBytes}
                                </TableCell>
                            </TableRow>
                        ))
                    )}
                </TableBody>
                <Dialog open={isExpanded} onOpenChange={handleDialogClose}>
                    <DialogContent className='w-[700px]'>
                        <DialogTitle>
                            <div className='text-lg font-semibold flex justify-between items-center gap-1'>
                                {(() => {
                                    const userEvent = userEvents.find(({ original }) => original.id === currentRowId)
                                    return userEvent ? getEventTypeLabel(userEvent.original.type) : 'Event Details'
                                })()}
                            </div>
                            <div className='text-xs text-white/70'>
                                {(() => {
                                    const userEvent = userEvents.find(({ original }) => original.id === currentRowId)
                                    return userEvent?.transformed.createdAt
                                })()}
                            </div>
                            {(() => {
                                const userEvent = userEvents.find(({ original }) => original.id === currentRowId)
                                return userEvent?.transformed.message && (
                                    <div className='text-sm text-white/80 mt-2'>
                                        {userEvent.transformed.message}
                                    </div>
                                )
                            })()}
                        </DialogTitle>
                        <JsonBlock
                            code={
                                userEvents.find(({ original }) => original.id === currentRowId)?.transformed.displayData || {}
                            }
                        />
                    </DialogContent>
                </Dialog>
            </Table>
        </>
    )
}