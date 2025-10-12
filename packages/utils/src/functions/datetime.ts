import dayjs from "dayjs";

export function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A';

    // Handle protobuf Timestamp objects with seconds and nanos
    if (typeof timestamp === 'object' && timestamp !== null && 'seconds' in timestamp) {
        // Convert bigint seconds to milliseconds and add nanoseconds
        const milliseconds = Number(timestamp.seconds) * 1000 + (timestamp.nanos || 0) / 1000000;
        return dayjs(milliseconds).format("YYYY-MM-DD HH:mm:ss");
    }

    // Handle Date objects and strings
    return dayjs(timestamp).format("YYYY-MM-DD HH:mm:ss");
}