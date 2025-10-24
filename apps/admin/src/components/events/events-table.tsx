import { type Event } from '@everstack/proto/everstack/events/v1/events_service_pb'
import { Maximize2, ui } from '@everstack/ui';
import { JsonBlock } from '@everstack/ui/components';
import { useState } from 'react';
import { transformEventForUser, getEventTypeLabel, isEventVisibleToUser } from '@/lib/event-transform';
import { ResponsiveTable, type ColumnConfig } from '@/ui/table';

const { Dialog, DialogContent, DialogTitle, TableCell } = ui;

export const EventsTable = ({ pageEvents }: { pageEvents: Event[] }) => {
    const [isExpanded, setIsExpanded] = useState(false);
    const [currentRowId, setCurrentRowId] = useState<string | null>(null);

    // Filter and transform events for user display
    const userEvents = pageEvents
        .filter(event => isEventVisibleToUser(event.type))
        .map(event => ({
            original: event,
            transformed: transformEventForUser(event)
        }));

    const handleDialogClose = () => {
        setIsExpanded(false);
    };

    const handleMouseLeave = () => {
        if (currentRowId && !isExpanded) {
            setCurrentRowId(null);
        }
    };

    const columns: ColumnConfig[] = [
        {
            id: 'type',
            header: 'Type',
            width: 'minmax(150px, 1fr)',
            render: (row: typeof userEvents[0]) => (
                <span className='break-words'>{row.original.type}</span>
            )
        },
        {
            id: 'details',
            header: 'Details',
            width: 'minmax(250px, 2.5fr)',
            render: (row: typeof userEvents[0]) => (
                <div
                    className='flex justify-between items-center w-full min-w-0'
                    onMouseEnter={() => setCurrentRowId(row.original.id)}
                    onMouseLeave={handleMouseLeave}
                >
                    <pre className='whitespace-nowrap py-0.5 flex-1 overflow-hidden overflow-ellipsis font-mono text-xs min-w-0'>
                        {JSON.stringify(row.transformed.displayData)}
                    </pre>
                    {currentRowId === row.original.id && (
                        <button
                            type='button'
                            aria-label='Expand payload'
                            className='rounded p-0.5 hover:bg-white hover:text-brand-main-950 cursor-pointer flex-shrink-0 ml-2'
                            onClick={(e) => {
                                e.stopPropagation();
                                setCurrentRowId(row.original.id);
                                setIsExpanded(true);
                            }}
                        >
                            <Maximize2 size={14} />
                        </button>
                    )}
                </div>
            )
        },
        {
            id: 'createdAt',
            header: 'Created At',
            width: 'minmax(140px, 1fr)',
            render: (row: typeof userEvents[0]) => (
                <span className='break-words text-sm text-white/70'>{row.transformed.createdAt}</span>
            )
        },
        {
            id: 'payloadSize',
            header: 'Payload Size',
            width: 'minmax(100px, 0.6fr)',
            render: (row: typeof userEvents[0]) => row.original.payloadSizeBytes
        }
    ];

    return (
        <>
            <ResponsiveTable
                columns={columns}
                data={userEvents}
                emptyMessage='No events found.'
                minTableWidth='750px'
                renderRow={(row, columns) => (
                    <>
                        {columns.map((column, colIdx) => (
                            <TableCell
                                key={colIdx}
                                className={`px-4 flex text-sm items-center text-white/90 min-w-0 ${column.className || ''}`}
                            >
                                {column.render ? column.render(row) : null}
                            </TableCell>
                        ))}
                    </>
                )}
            />
            <Dialog open={isExpanded} onOpenChange={handleDialogClose}>
                <DialogContent className='w-[700px] max-h-[80vh] overflow-y-auto scrollbar-macos'>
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
                    <div className='overflow-y-auto scrollbar-macos h-full'>
                        <JsonBlock
                            code={
                                userEvents.find(({ original }) => original.id === currentRowId)?.transformed.displayData || {}
                            }
                        />
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
