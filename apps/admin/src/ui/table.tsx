import { Loader2, ui } from '@everstack/ui';
import type { ReactNode } from 'react';

const { Table, TableHeader, TableHead, TableRow, TableCell, TableBody } = ui;

export interface ColumnConfig {
    header: string;
    width: string; // e.g., "200px", "minmax(350px,1fr)", "150px"
    accessor?: string;
    render?: (row: any) => ReactNode;
    className?: string;
}

interface ResponsiveTableProps<T = any> {
    columns: ColumnConfig[];
    data: T[];
    onRowClick?: (row: T) => void;
    isLoading?: boolean;
    emptyMessage?: string | ReactNode;
    minTableWidth?: string;
    rowClassName?: string | ((row: T) => string);
    renderRow?: (row: T, columns: ColumnConfig[]) => ReactNode;
    rowKey?: (row: T) => string | number;
}

export function ResponsiveTable<T = any>({
    columns,
    data,
    onRowClick,
    isLoading = false,
    emptyMessage = 'No data found.',
    minTableWidth = '800px',
    rowClassName = '',
    renderRow,
    rowKey,
}: ResponsiveTableProps<T>) {
    // Generate grid template from column configs
    const gridTemplate = columns.map(col => col.width).join(' ');

    return (
        <div className='w-full h-full flex flex-col overflow-x-auto overflow-y-hidden scrollbar-hide'>
            <div className='flex flex-col flex-1 min-h-0' style={{ minWidth: minTableWidth }}>
                {/* Sticky Header */}
                <div className='flex-shrink-0 bg-brand-main-950'>
                    <Table className='w-full'>
                        <TableHeader>
                            <TableRow
                                className='w-full border-b border-brand-main-600 hover:bg-transparent grid'
                                style={{ gridTemplateColumns: gridTemplate }}
                            >
                                {columns.map((column, idx) => (
                                    <TableHead
                                        key={idx}
                                        className={`px-4 flex items-center font-medium text-white/90 bg-brand-main-950 ${column.className || ''}`}
                                    >
                                        {column.header}
                                    </TableHead>
                                ))}
                            </TableRow>
                        </TableHeader>
                    </Table>
                </div>

                {/* Scrollable Body - scrollbar appears here */}
                <div className='flex-1 overflow-y-auto scrollbar-macos'>
                    <Table className='w-full'>
                        <TableBody className='w-full'>
                            {
                                isLoading && (
                                    <TableRow className='w-full flex items-center h-full justify-center border-b border-brand-main-500'>
                                        <TableCell colSpan={columns.length} className='h-full flex items-center justify-center text-center text-white/70'>
                                            <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                        </TableCell>
                                    </TableRow>
                                )
                            }
                            {data.length === 0 ? (
                                <TableRow className='w-full border-b border-brand-main-500'>
                                    <TableCell colSpan={columns.length} className='h-full text-center text-white/70'>
                                        {typeof emptyMessage === 'string' ? <span className='text-white/70'>{emptyMessage}</span> : emptyMessage}
                                    </TableCell>
                                </TableRow>
                            ) : (
                                data.map((row, rowIdx) => (
                                    <TableRow
                                        key={rowKey ? rowKey(row) : rowIdx}
                                        className={`w-full border-b border-white/5 py-0 grid ${typeof rowClassName === 'function' ? rowClassName(row) : (rowClassName || '')
                                            } ${onRowClick ? 'cursor-pointer hover:bg-brand-main-500/30' : ''}`}
                                        style={{ gridTemplateColumns: gridTemplate }}
                                        onClick={() => onRowClick?.(row)}
                                    >
                                        {renderRow ? (
                                            renderRow(row, columns)
                                        ) : (
                                            columns.map((column, colIdx) => (
                                                <TableCell
                                                    key={colIdx}
                                                    className={`px-4 flex items-center text-white/90 min-w-0 ${column.className || ''}`}
                                                >
                                                    {column.render
                                                        ? column.render(row)
                                                        : column.accessor
                                                            ? (row as any)[column.accessor]
                                                            : null}
                                                </TableCell>
                                            ))
                                        )}
                                    </TableRow>
                                ))
                            )}
                        </TableBody>
                    </Table>
                </div>
            </div>
        </div>
    );
}

