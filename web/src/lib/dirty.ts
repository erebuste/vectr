// True when two form snapshots hold the same values. Snapshots are flat objects of
// string | number | boolean; keys compare by name, values by ===.
export function sameValues(a: Record<string, unknown> | null, b: Record<string, unknown> | null): boolean {
  if (a === null || b === null) return true
  const keys = Object.keys(a)
  if (keys.length !== Object.keys(b).length) return false
  return keys.every((key) => Object.hasOwn(b, key) && a[key] === b[key])
}

// True when leaving fromPath for toPath should ask first: dirty and a different pathname.
export function shouldBlock(dirty: boolean, fromPath: string, toPath: string): boolean {
  return dirty && fromPath !== toPath
}

// What the leave guard should do for the router's blocker state:
// ask the user, let the navigation through (nothing left to lose), or nothing.
export function leaveAction(dirty: boolean, blockerState: string): "proceed" | "ask" | "none" {
  if (blockerState !== "blocked") return "none"
  return dirty ? "ask" : "proceed"
}
