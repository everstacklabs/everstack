import { ListError } from '@/components/layout/shell/list-error'
import { type Event } from '@everstack/proto/everstack/events/v1/events_service_pb'
import { Maximize2, ui } from '@everstack/ui';
import { Button, JsonBlock } from '@everstack/ui/components';
import { SkelRows } from '@everstack/ui/rows';
import { useMemo, useState } from 'react';
import { transformEventForUser, getEventTypeLabel, isEventVisibleToUser } from '@/lib/event-transform';
import { ResponsiveTable, type ColumnConfig } from '@/ui/table';
import { ListEmpty } from '@/components/layout/shell/list-empty';
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls';

const { Dialog, DialogContent, DialogTitle } = ui;

export const EventsTable = ({
    pageEvents,
    isLoading,
    error,
    onRetry,
    query = '',
    onClearSearch,
}: {
    pageEvents: Event[],
    isLoading?: boolean,
    error?: Error | null,
    onRetry: () => unknown,
    /** The page's search; rows match on type, message or payload. */
    query?: string,
    onClearSearch?: () => void,
}) => {
    const [isExpanded, setIsExpanded] = useState(false);
    const [currentRowId, setCurrentRowId] = useState<string | null>(null);

    // Filter and transform events for user display
    const userEvents = useMemo(
        () =>
            pageEvents
                .filter(event => isEventVisibleToUser(event.type))
                .map(event => ({
                    original: event,
                    transformed: transformEventForUser(event)
                })),
        [pageEvents],
    );

    const term = query.trim().toLowerCase();
    const shownEvents = useMemo(
        () =>
            term
                ? userEvents.filter(({ original, transformed }) =>
                      [original.type, transformed.message, JSON.stringify(transformed.displayData)]
                          .filter(Boolean)
                          .join(' ')
                          .toLowerCase()
                          .includes(term),
                  )
                : userEvents,
        [userEvents, term],
    );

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
            width: 200,
            minWidth: 150,
            render: (row: typeof userEvents[0]) => (
                <span className='break-words text-brand-main-50'>{row.original.type}</span>
            )
        },
        {
            id: 'details',
            header: 'Details',
            width: 400,
            minWidth: 250,
            resizable: true,
            render: (row: typeof userEvents[0]) => (
                <div
                    className='flex justify-between items-center w-full min-w-0'
                    onMouseEnter={() => setCurrentRowId(row.original.id)}
                    onMouseLeave={handleMouseLeave}
                >
                    <pre className='whitespace-nowrap py-0.5 flex-1 overflow-hidden overflow-ellipsis font-mono text-xs text-brand-main-200 min-w-0'>
                        {JSON.stringify(row.transformed.displayData)}
                    </pre>
                    {currentRowId === row.original.id && (
                        <QuietIconButton
                            label='Expand payload'
                            icon={<Maximize2 className='size-3.5' />}
                            className='ml-2 size-6'
                            onClick={(e) => {
                                e.stopPropagation();
                                setCurrentRowId(row.original.id);
                                setIsExpanded(true);
                            }}
                        />
                    )}
                </div>
            )
        },
        {
            id: 'createdAt',
            header: 'Created at',
            width: 180,
            minWidth: 140,
            render: (row: typeof userEvents[0]) => (
                <span className='break-words text-sm text-brand-main-300'>{row.transformed.createdAt}</span>
            )
        },
        {
            id: 'payloadSize',
            header: 'Payload size',
            width: 120,
            minWidth: 100,
            render: (row: typeof userEvents[0]) => (
                <span className='tabular-nums text-brand-main-300'>{row.original.payloadSizeBytes}</span>
            )
        }
    ];

    // The stream can fail after rows arrived; keep what loaded.
    if (error && userEvents.length === 0) {
        return (
            <ListError title="Couldn't load events" error={error} onRetry={onRetry} />
        );
    }

    if (isLoading && !error) {
        return <SkelRows count={8} label='Loading events' lead='none' lines={1} meta flush className='es-rule-b' />;
    }

    if (userEvents.length === 0) {
        return (
            <ListEmpty icon='solar:list-outline' title='No events in this time range'>
                Try another time range.
            </ListEmpty>
        );
    }

    if (shownEvents.length === 0) {
        return (
            <ListEmpty
                icon='lucide:search'
                title='No events match'
                action={
                    onClearSearch && (
                        <Button variant='outline' onClick={onClearSearch}>
                            Clear search
                        </Button>
                    )
                }
            >
                Nothing in this time range has those words in its type, message or details.
            </ListEmpty>
        );
    }

    const currentEvent = userEvents.find(({ original }) => original.id === currentRowId);

    return (
        <>
            <ResponsiveTable
                density="stream"
                tableId='settings-events'
                columns={columns}
                data={shownEvents}
                minTableWidth='750px'
                emptyMessage='No events match this view.'
                renderRow={(row, columns) =>
                    columns.map((column, colIdx) => (
                        <div
                            key={colIdx}
                            className={`px-4 py-1 flex items-center text-sm text-brand-main-100 min-w-0 ${column.className || ''}`}
                        >
                            {column.render ? column.render(row) : null}
                        </div>
                    ))
                }
            />
            <Dialog open={isExpanded} onOpenChange={handleDialogClose}>
                <DialogContent className='w-[700px] max-h-[80vh] overflow-y-auto scrollbar-macos'>
                    <DialogTitle>
                        <div className='text-lg font-semibold flex justify-between items-center gap-1'>
                            {currentEvent ? getEventTypeLabel(currentEvent.original.type) : 'Event details'}
                        </div>
                        <div className='text-xs font-normal text-brand-main-300'>
                            {currentEvent?.transformed.createdAt}
                        </div>
                        {currentEvent?.transformed.message && (
                            <div className='text-sm font-normal text-brand-main-200 mt-2'>
                                {currentEvent.transformed.message}
                            </div>
                        )}
                    </DialogTitle>
                    <div className='overflow-y-auto scrollbar-macos h-full'>
                        <JsonBlock code={currentEvent?.transformed.displayData || {}} />
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
