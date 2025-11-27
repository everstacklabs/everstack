import { cn } from '@/lib/utils';
import { ArrowUpDown, ArrowUp, ArrowDown, MoreVertical, GripVertical, ui } from '@everstack/ui';
import type { ReactNode } from 'react';
import { useState, useRef, useEffect, useCallback } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';

export type SortDirection = 'asc' | 'desc' | null;
export type { ColumnDef, Row } from '@tanstack/react-table';


export interface ColumnConfig<T = any> {
    id: string;
    header: string;
    width?: string | number;
    minWidth?: number;
    maxWidth?: number;
    accessor?: keyof T | string;
    render?: (row: T) => ReactNode;
    className?: string;
    sortable?: boolean;
    resizable?: boolean;
}

export interface RowAction<T = any> {
    label: string;
    icon?: ReactNode;
    onClick: (row: T) => void;
    variant?: 'default' | 'destructive';
    disabled?: (row: T) => boolean;
}

interface ResponsiveTableProps<T = any> {
    columns: ColumnConfig<T>[];
    data: T[];
    onRowClick?: (row: T) => void;
    isLoading?: boolean;
    isFetching?: boolean;
    emptyMessage?: string | ReactNode;
    minTableWidth?: string;
    rowClassName?: string | ((row: T) => string);
    renderRow?: (row: T, columns: ColumnConfig<T>[]) => ReactNode;
    rowKey?: (row: T) => string | number;
    rowRefs?: React.RefObject<Map<string | number, HTMLTableRowElement | null>>;
    enableSelection?: boolean;
    selectedRows?: Set<string | number>;
    onSelectionChange?: (selected: Set<string | number>) => void;
    sortColumn?: string;
    sortDirection?: SortDirection;
    onSortChange?: (columnId: string, direction: SortDirection) => void;
    rowActions?: RowAction<T>[];
    loadingState?: ReactNode;
    enableResizing?: boolean;
    emptyMessageClassName?: string;
    enableVirtualization?: boolean;
    estimatedRowHeight?: number;
    onScrollNearEnd?: () => void;
    isLoadingMore?: boolean;
}



// Helper: Get minimum width for column
function getMinWidth(col: any): string {
    return col.minWidth ? `${col.minWidth}px` : '80px';
}

export function ResponsiveTable<T = any>({
    columns,
    data,
    onRowClick,
    isLoading = false,
    emptyMessage = 'No data found.',
    minTableWidth = '1600px',
    rowClassName = '',
    renderRow,
    rowKey,
    rowRefs,
    enableSelection = false,
    selectedRows = new Set(),
    onSelectionChange,
    sortColumn,
    sortDirection,
    onSortChange,
    rowActions,
    enableResizing = true,
    emptyMessageClassName,
    enableVirtualization = false,
    estimatedRowHeight = 40,
    onScrollNearEnd,
    isLoadingMore = false,
    // loadingState,
}: ResponsiveTableProps<T>) {
    // Reference isLoading to satisfy linters even when consumers handle emptyMessage UX during loading
    const [internalSortColumn, setInternalSortColumn] = useState<string>();
    const [internalSortDirection, setInternalSortDirection] = useState<SortDirection>(null);
    const effectiveSortColumn = sortColumn ?? internalSortColumn;
    const effectiveSortDirection = sortDirection ?? internalSortDirection;

    // Column widths for resizing
    const [columnWidths, setColumnWidths] = useState<Map<string, string>>(
        new Map(columns.map(col => [col.id, getColumnWidth(col, new Map())]))
    );

    // Track which columns have been manually resized
    const [manuallyResizedColumns, setManuallyResizedColumns] = useState<Set<string>>(new Set());

    // Resizing state
    const [resizingColumn, setResizingColumn] = useState<string | null>(null);
    const resizeStartX = useRef(0);
    const resizeStartWidth = useRef(0);

    // Container width tracking for auto-stretch
    const viewportRef = useRef<HTMLDivElement>(null);
    const headerScrollRef = useRef<HTMLDivElement>(null);
    const headerRef = useRef<HTMLDivElement>(null);
    const [containerWidth, setContainerWidth] = useState(0);

    // Update column widths when columns change
    useEffect(() => {
        setColumnWidths(new Map(columns.map(col => [col.id, getColumnWidth(col, new Map())])));
        setManuallyResizedColumns(new Set()); // Reset manual resize tracking on column change
    }, [columns]);

    // Track container width
    useEffect(() => {
        if (!el) return;

        const ro = new ResizeObserver(() => setContainerWidth(el.clientWidth || 0));
        ro.observe(el);
        setContainerWidth(el.clientWidth || 0);

        return () => ro.disconnect();
    }, []);

    // Set up virtualizer for row virtualization
    const rowVirtualizer = useVirtualizer({
        count: enableVirtualization ? data.length : 0,
        getScrollElement: () => viewportRef.current,
        overscan: 5,
        enabled: enableVirtualization,
    });

    // Scroll to selected row when it changes
    useEffect(() => {
        if (!enableVirtualization || !rowKey) return;

        const selectedKey = Array.from(selectedRows)[0];
        if (!selectedKey) return;

        const selectedIndex = data.findIndex(row => {
            const key = rowKey(row);
            return key === selectedKey;
        });

        if (selectedIndex >= 0) {
            rowVirtualizer.scrollToIndex(selectedIndex, {
                align: 'auto',
                behavior: 'smooth',
            });
        }
    }, [selectedRows, data, enableVirtualization, rowKey, rowVirtualizer]);

    // Detect when user scrolls near the end for infinite scroll
    useEffect(() => {
        if (!enableVirtualization || !onScrollNearEnd || data.length === 0) return;

        const virtualItems = rowVirtualizer.getVirtualItems();
        if (virtualItems.length === 0) return;

        const lastVirtualItem = virtualItems[virtualItems.length - 1];
        const threshold = 10; // Trigger when within last 10 items

        // Check if we're near the end
        if (lastVirtualItem && lastVirtualItem.index >= data.length - threshold) {
            onScrollNearEnd();
        }
    }, [rowVirtualizer.getVirtualItems(), data.length, enableVirtualization, onScrollNearEnd]);

    // Sync horizontal scroll between header and body
    useEffect(() => {
        const headerScroll = headerScrollRef.current;
        const bodyScroll = viewportRef.current;

        if (!headerScroll || !bodyScroll) return;

        const syncHeaderScroll = () => {
            if (headerScroll && bodyScroll) {
                headerScroll.scrollLeft = bodyScroll.scrollLeft;
            }
        };

        const syncBodyScroll = () => {
            if (headerScroll && bodyScroll) {
                bodyScroll.scrollLeft = headerScroll.scrollLeft;
            }
        };

        bodyScroll.addEventListener('scroll', syncHeaderScroll);
        headerScroll.addEventListener('scroll', syncBodyScroll);

        return () => {
            bodyScroll.removeEventListener('scroll', syncHeaderScroll);
            headerScroll.removeEventListener('scroll', syncBodyScroll);
        };
    }, []);

    // Build all columns (selection + data + actions)
    const allColumns = [
        ...(enableSelection ? [{ id: '__selection', header: '', width: '40px', minWidth: 40, maxWidth: 40, resizable: false }] : []),
        ...columns,
        ...(rowActions?.length ? [{ id: '__actions', header: '', width: '50px', minWidth: 50, maxWidth: 50, resizable: false }] : []),
    ];


    const autoColumns = allColumns.filter(col => !manuallyResizedColumns.has(col.id));
    const autoColumnsTotal = autoColumns.reduce((sum, col) => sum + getColumnWidthPx(col, columnWidths), 0);

    const shouldStretchToFill = totalDesired > 0 && containerWidth > 0 && totalDesired < containerWidth;

    // Generate grid template
    const gridTemplate = allColumns.map((col) => {
        const widthStr = getColumnWidth(col, columnWidths);
        if (widthStr.startsWith('minmax(')) return widthStr;

        const minPx = getMinWidth(col);

        // If this column has been manually resized, use fixed width to prevent other columns from adjusting
        if (manuallyResizedColumns.has(col.id)) {
            return widthStr;
        }

        if (shouldStretchToFill) {
            // Calculate fraction based only on auto-sized columns
            const desiredPx = getColumnWidthPx(col, columnWidths);
            const fraction = autoColumnsTotal > 0 ? desiredPx / autoColumnsTotal : 1 / autoColumns.length;
            const frValue = (fraction * autoColumns.length).toFixed(4).replace(/\.0+$/, '');
            return `minmax(${minPx}, ${frValue}fr)`;
        }

        return `minmax(${minPx}, ${widthStr})`;
    }).join(' ');

    // Sorting
    const handleSort = useCallback((columnId: string) => {
        const column = columns.find(col => col.id === columnId);
        if (!column?.sortable && columnId !== 'time') return;

        const currentDir = (sortColumn === columnId ? sortDirection : undefined)
            ?? (internalSortColumn === columnId ? internalSortDirection : null);

        let newDirection: SortDirection = 'asc';
        if (currentDir === 'asc') newDirection = 'desc';
        else if (currentDir === 'desc') newDirection = null;

        setInternalSortColumn(newDirection ? columnId : undefined);
        setInternalSortDirection(newDirection);
        onSortChange?.(columnId, newDirection);
    }, [columns, sortColumn, sortDirection, onSortChange, internalSortColumn, internalSortDirection]);

    // Selection
    const handleSelectAll = useCallback(() => {
        if (!onSelectionChange) return;
        if (selectedRows.size === data.length) {
            onSelectionChange(new Set());
        } else {
            onSelectionChange(new Set(data.map((row, idx) => rowKey ? rowKey(row) : idx)));
        }
    }, [data, selectedRows, onSelectionChange, rowKey]);

    const handleSelectRow = useCallback((key: string | number) => {
        if (!onSelectionChange) return;
        const newSelection = new Set(selectedRows);
        if (newSelection.has(key)) {
            newSelection.delete(key);
        } else {
            newSelection.add(key);
        }
        onSelectionChange(newSelection);
    }, [selectedRows, onSelectionChange]);

    // Resizing
    const handleResizeStart = useCallback((e: React.MouseEvent, columnId: string) => {
        e.preventDefault();
        e.stopPropagation();

        // Find the actual column from allColumns to get proper width
        const column = allColumns.find(col => col.id === columnId);
        if (!column) return;

        setResizingColumn(columnId);
        resizeStartX.current = e.clientX;

        // Get the actual rendered width from the DOM element
        const headerElement = (e.target as HTMLElement).closest('[data-column-id]') as HTMLElement;
        if (headerElement) {
            resizeStartWidth.current = headerElement.offsetWidth;
        } else {
            // Fallback to calculated width
            const currentWidth = columnWidths.get(columnId);
            if (currentWidth && currentWidth.endsWith('px')) {
                resizeStartWidth.current = parseInt(currentWidth.replace('px', ''), 10);
            } else {
                resizeStartWidth.current = getColumnWidthPx(column, columnWidths);
            }
        }
    }, [columnWidths, allColumns]);

    useEffect(() => {
        if (!resizingColumn) return;

        const handleMouseMove = (e: MouseEvent) => {
            const column = allColumns.find(col => col.id === resizingColumn);
            if (!column) return;

            let newWidth = resizeStartWidth.current + (e.clientX - resizeStartX.current);


            newWidth = Math.max(newWidth, minWidth);
            if (maxWidth) newWidth = Math.min(newWidth, maxWidth);

            setColumnWidths(prev => {
                const updated = new Map(prev);
                updated.set(resizingColumn, `${newWidth}px`);
                return updated;
            });

            // Mark this column as manually resized
            setManuallyResizedColumns(prev => new Set(prev).add(resizingColumn));
        };

        const handleMouseUp = () => setResizingColumn(null);

        document.addEventListener('mousemove', handleMouseMove);
        document.addEventListener('mouseup', handleMouseUp);
        return () => {
            document.removeEventListener('mousemove', handleMouseMove);
            document.removeEventListener('mouseup', handleMouseUp);
        };
    }, [resizingColumn, allColumns]);

    const isAllSelected = data.length > 0 && selectedRows.size === data.length;
    const isSomeSelected = selectedRows.size > 0 && selectedRows.size < data.length;

}

// Row actions dropdown menu component
function RowActionsMenu<T>({ row, actions }: { row: T; actions: RowAction<T>[] }) {

}
