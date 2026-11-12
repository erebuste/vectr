import { ApiError } from "@/lib/api"

export type UploadOptions = {
  expires?: string
  maxViews?: number
  password?: string
  nameFormat?: string
  convert?: string
  keepName?: boolean
  domain?: string
  purpose?: "import"
}

export type UploadResult = { url: string; name: string }

type Chunk = { index: number; start: number; end: number }

type UploadStatus = {
  chunkBytes: number
  received: number[]
  done?: UploadResult
}

// Three tries. The third failure rejects. Sleeps are 1s then 2s.
// 4s is the next pause and is not used, so a fourth try never happens.
const retryPausesMs = [1000, 2000, 4000]
const maxAttempts = 3
const finishedPiece = "This upload is already finished."

type UploadConfig = {
  chunkBytes: number
  sleep: (ms: number) => Promise<void>
}

const config: UploadConfig = {
  chunkBytes: 8 * 1024 * 1024,
  sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
}

export function configureUpload(next: Partial<UploadConfig>): void {
  if (next.chunkBytes !== undefined) config.chunkBytes = next.chunkBytes
  if (next.sleep !== undefined) config.sleep = next.sleep
}

export function planChunks(size: number, chunkBytes: number): Chunk[] {
  if (chunkBytes < 1) throw new Error("chunkBytes must be at least 1")
  const chunks: Chunk[] = []
  if (size <= 0) return chunks
  let index = 0
  for (let start = 0; start < size; start += chunkBytes) {
    chunks.push({ index, start, end: Math.min(start + chunkBytes, size) })
    index += 1
  }
  return chunks
}

export async function uploadFile(
  file: File,
  opts: UploadOptions,
  onProgress: (sent: number, total: number) => void,
  signal?: AbortSignal,
): Promise<UploadResult> {
  throwIfAborted(signal)
  onProgress(0, file.size)
  // An import zip always uses the split upload, including a small one: the single
  // POST is a file upload and does not accept X-Vectr-Purpose.
  if (opts.purpose !== "import" && file.size <= config.chunkBytes) {
    const result = await uploadSmall(file, opts, signal)
    onProgress(file.size, file.size)
    return result
  }
  return uploadLarge(file, opts, onProgress, signal)
}

// uploadImport sends a Vectr export zip through the split upload. Complete answers 202 with the job.
export async function uploadImport(
  file: File,
  onProgress: (sent: number, total: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  await uploadFile(file, { purpose: "import" }, onProgress, signal)
}

function storageKey(file: File, purpose?: string): string {
  const base = `vectr-upload:${file.name}:${file.size}:${file.lastModified}`
  return purpose ? `${base}:${purpose}` : base
}

function storedId(file: File, purpose?: string): string | null {
  try {
    const id = sessionStorage.getItem(storageKey(file, purpose))
    return id ? id : null
  } catch {
    return null
  }
}

function storeId(file: File, id: string, purpose?: string): void {
  try {
    sessionStorage.setItem(storageKey(file, purpose), id)
  } catch {
    // Private mode can reject storage. The upload still runs.
  }
}

function clearId(file: File, purpose?: string): void {
  try {
    sessionStorage.removeItem(storageKey(file, purpose))
  } catch {
    // Ignore a storage failure. The server copy is already finished.
  }
}

async function uploadLarge(
  file: File,
  opts: UploadOptions,
  onProgress: (sent: number, total: number) => void,
  signal?: AbortSignal,
): Promise<UploadResult> {
  let id = storedId(file, opts.purpose)
  let status: UploadStatus | null = null
  if (id) {
    try {
      status = await getStatus(id, signal)
    } catch (err) {
      if (!(err instanceof ApiError) || err.status !== 404) throw err
      clearId(file, opts.purpose)
      id = null
    }
    if (status?.done && opts.purpose !== "import") return finish(file, status.done, onProgress, opts.purpose)
  }
  if (!id) {
    id = await createUpload(file, opts, signal)
    storeId(file, id, opts.purpose)
    status = await getStatus(id, signal)
    if (status.done && opts.purpose !== "import") return finish(file, status.done, onProgress, opts.purpose)
  }
  if (!id || !status) throw new ApiError(0, "Upload failed.")

  const pieceBytes = status.chunkBytes >= 1 ? status.chunkBytes : config.chunkBytes
  const received = new Set(status.received)
  let sent = 0
  for (const piece of planChunks(file.size, pieceBytes)) {
    throwIfAborted(signal)
    const length = piece.end - piece.start
    if (received.has(piece.index)) {
      sent += length
      onProgress(sent, file.size)
      continue
    }
    const done = await putPiece(id, piece.index, file.slice(piece.start, piece.end), signal)
    if (done) return finish(file, done, onProgress, opts.purpose)
    sent += length
    onProgress(sent, file.size)
  }
  return finish(file, await completeUpload(id, opts, signal), onProgress, opts.purpose)
}

function finish(
  file: File,
  result: UploadResult,
  onProgress: (sent: number, total: number) => void,
  purpose?: string,
): UploadResult {
  clearId(file, purpose)
  onProgress(file.size, file.size)
  return result
}

async function uploadSmall(file: File, opts: UploadOptions, signal?: AbortSignal): Promise<UploadResult> {
  const body = new FormData()
  body.append("file", file)
  const response = await request("POST", "/api/upload", { body, headers: optionHeaders(opts), signal })
  return readDone(response)
}

async function createUpload(file: File, opts: UploadOptions, signal?: AbortSignal): Promise<string> {
  const response = await request("POST", "/api/uploads", {
    body: JSON.stringify({ filename: file.name, size: file.size }),
    headers: { ...optionHeaders(opts), "Content-Type": "application/json" },
    signal,
  })
  const payload = await readJson(response)
  if (!response.ok) throw new ApiError(response.status, messageFrom(payload, fallback(response)))
  if (!isRecord(payload) || typeof payload.id !== "string" || payload.id === "") {
    throw new ApiError(response.status, "Upload failed.")
  }
  return payload.id
}

async function getStatus(id: string, signal?: AbortSignal): Promise<UploadStatus> {
  const response = await withRetries("GET", uploadPath(id), { signal })
  return parseStatus(await readJson(response))
}

async function putPiece(id: string, index: number, body: Blob, signal?: AbortSignal): Promise<UploadResult | undefined> {
  const path = `${uploadPath(id)}/${index}`
  let lastError = new ApiError(0, "Upload failed.")
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    throwIfAborted(signal)
    try {
      const response = await request("PUT", path, { body, signal })
      if (response.ok) return undefined
      const payload = await readJson(response)
      const message = messageFrom(payload, fallback(response))
      if (response.status === 409 && message === finishedPiece) return finishedUpload(id, message, signal)
      const error = new ApiError(response.status, message)
      if (response.status < 500) throw error
      lastError = error
    } catch (err) {
      if (isAbort(err) || (err instanceof ApiError && err.status > 0 && err.status < 500)) throw err
      lastError = err instanceof ApiError ? err : new ApiError(0, err instanceof Error ? err.message : "Upload failed.")
    }
    if (attempt + 1 < maxAttempts) await pause(attempt, signal)
  }
  throw lastError
}

async function finishedUpload(id: string, message: string, signal?: AbortSignal): Promise<UploadResult> {
  const follow = await request("GET", uploadPath(id), { signal })
  const payload = await readJson(follow)
  if (!follow.ok) throw new ApiError(follow.status, messageFrom(payload, fallback(follow)))
  const status = parseStatus(payload)
  if (status.done) return status.done
  throw new ApiError(409, message)
}

async function completeUpload(id: string, opts: UploadOptions, signal?: AbortSignal): Promise<UploadResult> {
  const response = await withRetries("POST", `${uploadPath(id)}/complete`, { signal })
  if (opts.purpose === "import") {
    const payload = await readJson(response)
    if (!response.ok) throw new ApiError(response.status, messageFrom(payload, fallback(response)))
    return { url: "", name: "" }
  }
  return readDone(response)
}

async function withRetries(
  method: string,
  path: string,
  init: { body?: BodyInit; headers?: HeadersInit; signal?: AbortSignal },
): Promise<Response> {
  let lastError = new ApiError(0, "Upload failed.")
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    throwIfAborted(init.signal)
    try {
      const response = await request(method, path, init)
      if (response.ok) return response
      const payload = await readJson(response)
      const error = new ApiError(response.status, messageFrom(payload, fallback(response)))
      // 507 is "not enough disk" for an import. Retrying it does not help.
      if (response.status < 500 || response.status === 507) throw error
      lastError = error
    } catch (err) {
      if (isAbort(err) || (err instanceof ApiError && err.status > 0 && err.status < 500)) throw err
      lastError = err instanceof ApiError ? err : new ApiError(0, err instanceof Error ? err.message : "Upload failed.")
    }
    if (attempt + 1 < maxAttempts) await pause(attempt, init.signal)
  }
  throw lastError
}

async function pause(attempt: number, signal?: AbortSignal): Promise<void> {
  const ms = retryPausesMs[attempt] ?? retryPausesMs[retryPausesMs.length - 1]
  await config.sleep(ms)
  throwIfAborted(signal)
}

function optionHeaders(opts: UploadOptions): Record<string, string> {
  const headers: Record<string, string> = {}
  if (opts.expires) headers["X-Vectr-Expires"] = opts.expires
  if (typeof opts.maxViews === "number") headers["X-Vectr-Max-Views"] = String(opts.maxViews)
  if (opts.password) headers["X-Vectr-Password"] = opts.password
  if (opts.nameFormat) headers["X-Vectr-Name-Format"] = opts.nameFormat
  if (opts.convert) headers["X-Vectr-Convert"] = opts.convert
  if (opts.keepName === true) headers["X-Vectr-Keep-Name"] = "on"
  if (opts.keepName === false) headers["X-Vectr-Keep-Name"] = "off"
  if (opts.domain) headers["X-Vectr-Domain"] = opts.domain
  if (opts.purpose) headers["X-Vectr-Purpose"] = opts.purpose
  return headers
}

function uploadPath(id: string): string {
  return `/api/uploads/${encodeURIComponent(id)}`
}

function request(
  method: string,
  path: string,
  init: { body?: BodyInit; headers?: HeadersInit; signal?: AbortSignal },
): Promise<Response> {
  const headers = new Headers(init.headers)
  headers.set("X-Requested-With", "vectr")
  return fetch(path, {
    method,
    credentials: "same-origin",
    headers,
    body: init.body,
    signal: init.signal,
  })
}

async function readDone(response: Response): Promise<UploadResult> {
  const payload = await readJson(response)
  if (!response.ok) throw new ApiError(response.status, messageFrom(payload, fallback(response)))
  if (!isDone(payload)) throw new ApiError(response.status, "Upload failed.")
  return { url: payload.url, name: payload.name }
}

function parseStatus(payload: unknown): UploadStatus {
  const record = isRecord(payload) ? payload : {}
  const chunkBytes = typeof record.chunkBytes === "number" ? record.chunkBytes : 0
  const received = Array.isArray(record.received)
    ? record.received.filter((item): item is number => typeof item === "number")
    : []
  return { chunkBytes, received, done: isDone(record.done) ? record.done : undefined }
}

function isDone(value: unknown): value is UploadResult {
  return isRecord(value) && typeof value.url === "string" && value.url !== "" && typeof value.name === "string"
}

async function readJson(response: Response): Promise<unknown> {
  const text = await response.text()
  if (text === "") return undefined
  try {
    return JSON.parse(text) as unknown
  } catch {
    return undefined
  }
}

function messageFrom(payload: unknown, fallbackMessage: string): string {
  if (isRecord(payload) && typeof payload.error === "string" && payload.error !== "") return payload.error
  return fallbackMessage || "Upload failed."
}

function fallback(response: Response): string {
  return response.statusText || "Upload failed."
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null
}

function throwIfAborted(signal?: AbortSignal): void {
  if (!signal?.aborted) return
  if (signal.reason instanceof Error) throw signal.reason
  throw new DOMException("The upload was cancelled.", "AbortError")
}

function isAbort(err: unknown): boolean {
  return err instanceof Error && err.name === "AbortError"
}
