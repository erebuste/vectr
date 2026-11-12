// api talks to the Vectr server. Every call carries the header the server
// requires on cookie-authenticated requests, and the browser cookie.
export class ApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = "ApiError"
    this.status = status
  }
}

export type Domain = {
  origin: string
  isPrimary: boolean
  createdAt: string
}

export type Session = {
  id: number
  username: string
  role: string
  linkBaseUrl: string
  domains: Domain[]
  domain: string
  maxUploadBytes: number
  chunkBytes: number
}

function isSignIn(method: string, path: string): boolean {
  return method.toUpperCase() === "POST" && path === "/api/login"
}

function errorMessage(payload: unknown, fallback: string): string {
  if (typeof payload === "object" && payload !== null && "error" in payload) {
    const message = payload.error
    if (typeof message === "string" && message !== "") return message
  }
  return fallback
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { "X-Requested-With": "vectr" }
  const init: RequestInit = { method, credentials: "same-origin", headers }
  if (body !== undefined) {
    headers["Content-Type"] = "application/json"
    init.body = JSON.stringify(body)
  }

  const response = await fetch(path, init)
  if (response.status === 204) return undefined as T

  const text = await response.text()
  let payload: unknown
  if (text !== "") {
    try {
      payload = JSON.parse(text) as unknown
    } catch {
      payload = undefined
    }
  }
  if (!response.ok) {
    if (response.status === 401 && !isSignIn(method, path)) {
      window.location.assign("/login")
    }
    throw new ApiError(response.status, errorMessage(payload, response.statusText))
  }
  return payload as T
}
