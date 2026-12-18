export function fileCount(count: number) {
  return count.toLocaleString('en-US') + (count === 1 ? ' file' : ' files')
}

export function bucketSize(bytes: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB']
  let unit = 0
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024
    unit++
  }
  return bytes.toLocaleString('en-US', { maximumFractionDigits: 1 }) + ' ' + units[unit]
}
