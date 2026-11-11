const units = ["B", "KB", "MB", "GB", "TB"]

// 1024-based. At most one decimal, and no trailing ".0". Stops at TB.
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 1024) return `${Math.trunc(n)} B`
  let value = n
  let unit = 0
  while (unit < units.length - 1 && value >= 1024) {
    value /= 1024
    unit += 1
  }
  let rounded = Math.round(value * 10) / 10
  if (rounded >= 1024 && unit < units.length - 1) {
    rounded /= 1024
    unit += 1
  }
  const text = Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1)
  return `${text} ${units[unit]}`
}
