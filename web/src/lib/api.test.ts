import { afterEach, expect, test, vi } from "vitest"
import { ApiError, api } from "./api.ts"

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

test("sends the header and credentials", async () => {
  const fetchMock = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }))
  vi.stubGlobal("fetch", fetchMock)

  await api("GET", "/api/me")

  expect(fetchMock).toHaveBeenCalledWith(
    "/api/me",
    expect.objectContaining({
      method: "GET",
      credentials: "same-origin",
      headers: expect.objectContaining({ "X-Requested-With": "vectr" }),
    }),
  )
})

test("throws ApiError with the server's message", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      new Response(JSON.stringify({ error: "No file was sent." }), {
        status: 400,
        headers: { "Content-Type": "application/json" },
      }),
    ),
  )

  const error = await api("POST", "/api/upload", {}).catch((err: unknown) => err)
  expect(error).toBeInstanceOf(ApiError)
  expect(error).toMatchObject({ status: 400, message: "No file was sent." })
})

test("returns undefined on 204", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })))
  await expect(api("POST", "/api/logout")).resolves.toBeUndefined()
})

test("sends the browser to /login on 401 except the sign-in call", async () => {
  const assign = vi.fn()
  vi.stubGlobal("location", { assign })
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify({ error: "Sign in first." }), { status: 401 })),
  )

  await expect(api("GET", "/api/me")).rejects.toMatchObject({ status: 401, message: "Sign in first." })
  expect(assign).toHaveBeenCalledWith("/login")

  assign.mockClear()
  await expect(api("POST", "/api/login", { username: "a", password: "b" })).rejects.toMatchObject({
    status: 401,
  })
  expect(assign).not.toHaveBeenCalled()
})
