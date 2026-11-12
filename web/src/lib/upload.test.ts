import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { configureUpload, planChunks, uploadFile, uploadImport } from "./upload.ts"

const done = { url: "https://i.tagged.icu/i/abcdefgh.bin", name: "abcdefgh.bin" }

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  sessionStorage.clear()
  configureUpload({
    chunkBytes: 8 * 1024 * 1024,
    sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
  })
})

beforeEach(() => {
  sessionStorage.clear()
})

function fileOf(size: number, name = "a.bin", lastModified = 1_700_000_000_000): File {
  const bytes = new Uint8Array(size)
  for (let i = 0; i < size; i++) bytes[i] = i + 1
  return new File([bytes], name, { lastModified, type: "application/octet-stream" })
}

function storageKey(file: File): string {
  return `vectr-upload:${file.name}:${file.size}:${file.lastModified}`
}

type Call = { url: string; init: RequestInit }

function methodOf(init: RequestInit): string {
  return (init.method ?? "GET").toUpperCase()
}

function header(init: RequestInit, name: string): string | null {
  return new Headers(init.headers).get(name)
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

function install(handler: (url: string, init: RequestInit) => Response | Promise<Response>): Call[] {
  const calls: Call[] = []
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const request = init ?? {}
      calls.push({ url, init: request })
      return handler(url, request)
    }),
  )
  return calls
}

test("planChunks exact multiple", () => {
  expect(planChunks(8, 4)).toEqual([
    { index: 0, start: 0, end: 4 },
    { index: 1, start: 4, end: 8 },
  ])
})

test("planChunks remainder", () => {
  expect(planChunks(10, 4)).toEqual([
    { index: 0, start: 0, end: 4 },
    { index: 1, start: 4, end: 8 },
    { index: 2, start: 8, end: 10 },
  ])
})

test("planChunks smaller than chunk", () => {
  expect(planChunks(3, 4)).toEqual([{ index: 0, start: 0, end: 3 }])
})

test("uploadFile small uses one request", async () => {
  const file = fileOf(4)
  configureUpload({ chunkBytes: 4 })
  const calls = install(() => json(done))

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  expect(calls).toHaveLength(1)
  expect(methodOf(calls[0].init)).toBe("POST")
  expect(calls[0].url).toBe("/api/upload")
  expect(calls[0].init.credentials).toBe("same-origin")
  expect(header(calls[0].init, "X-Requested-With")).toBe("vectr")
  expect(header(calls[0].init, "Content-Type")).toBeNull()
  expect(calls[0].init.body).toBeInstanceOf(FormData)
  expect((calls[0].init.body as FormData).get("file")).toBe(file)
})

test("uploadFile large sends every piece then completes", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET" && url === "/api/uploads/up1") return json({ chunkBytes: 4, received: [] })
    if (method === "PUT" && /^\/api\/uploads\/up1\/\d+$/.test(url)) return new Response(null, { status: 204 })
    if (method === "POST" && url === "/api/uploads/up1/complete") return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })
  const progress: [number, number][] = []

  await expect(uploadFile(file, {}, (sent, total) => progress.push([sent, total]))).resolves.toEqual(done)

  expect(calls.map((call) => `${methodOf(call.init)} ${call.url}`)).toEqual([
    "POST /api/uploads",
    "GET /api/uploads/up1",
    "PUT /api/uploads/up1/0",
    "PUT /api/uploads/up1/1",
    "PUT /api/uploads/up1/2",
    "POST /api/uploads/up1/complete",
  ])
  expect(JSON.parse(String(calls[0].init.body))).toEqual({ filename: "a.bin", size: 10 })
  const pieces = await Promise.all(
    calls.filter((call) => methodOf(call.init) === "PUT").map(async (call) => [...new Uint8Array(await (call.init.body as Blob).arrayBuffer())]),
  )
  expect(pieces).toEqual([
    [1, 2, 3, 4],
    [5, 6, 7, 8],
    [9, 10],
  ])
  expect(progress).toContainEqual([4, 10])
  expect(progress).toContainEqual([8, 10])
  expect(progress.at(-1)).toEqual([10, 10])
  expect(sessionStorage.getItem(storageKey(file))).toBeNull()
})

test("uploadFile keeps the upload id until the upload finishes", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  let seen = ""
  install((url, init) => {
    const method = methodOf(init)
    if (method === "PUT") seen = sessionStorage.getItem(storageKey(file)) ?? ""
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [] })
    if (method === "PUT") return new Response(null, { status: 204 })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await uploadFile(file, {}, () => {})

  expect(seen).toBe("up1")
  expect(sessionStorage.getItem(storageKey(file))).toBeNull()
})

test("uploadFile skips received pieces", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [0, 1] })
    if (method === "PUT") return new Response(null, { status: 204 })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  const puts = calls.filter((call) => methodOf(call.init) === "PUT").map((call) => call.url)
  expect(puts).toEqual(["/api/uploads/up1/2"])
})

test("uploadFile retries a failed piece", async () => {
  const sleep = vi.fn(async (_ms: number) => {})
  configureUpload({ chunkBytes: 4, sleep })
  const file = fileOf(10)
  let failures = 2
  install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [] })
    if (method === "PUT" && url.endsWith("/1")) {
      if (failures > 0) {
        failures -= 1
        return json({ error: "The disk is full." }, 500)
      }
    }
    if (method === "PUT") return new Response(null, { status: 204 })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)
  expect(sleep.mock.calls.map((call) => call[0])).toEqual([1000, 2000])

  sessionStorage.clear()
  sleep.mockClear()
  let rejected = 3
  install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up2", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [] })
    if (method === "PUT" && url.endsWith("/1")) {
      if (rejected > 0) {
        rejected -= 1
        return json({ error: "The disk is full." }, 500)
      }
    }
    if (method === "PUT") return new Response(null, { status: 204 })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).rejects.toThrow("The disk is full.")
  expect(rejected).toBe(0)
  expect(sessionStorage.getItem(storageKey(file))).toBe("up2")
})

test("uploadFile sends option headers", async () => {
  const opts = {
    nameFormat: "filename",
    convert: "png" as const,
    keepName: false,
    domain: "https://i.tagged.icu",
  }
  const small = fileOf(3, "named.bin")
  configureUpload({ chunkBytes: 8 })
  const smallCalls = install(() => json(done))

  await uploadFile(small, opts, () => {})

  expect(header(smallCalls[0].init, "X-Vectr-Name-Format")).toBe("filename")
  expect(header(smallCalls[0].init, "X-Vectr-Convert")).toBe("png")
  expect(header(smallCalls[0].init, "X-Vectr-Keep-Name")).toBe("off")
  expect(header(smallCalls[0].init, "X-Vectr-Domain")).toBe("https://i.tagged.icu")

  const large = fileOf(10, "named-large.bin")
  configureUpload({ chunkBytes: 4 })
  const largeCalls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [0, 1, 2] })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await uploadFile(large, opts, () => {})

  const create = largeCalls[0]
  expect(methodOf(create.init)).toBe("POST")
  expect(create.url).toBe("/api/uploads")
  expect(header(create.init, "X-Vectr-Name-Format")).toBe("filename")
  expect(header(create.init, "X-Vectr-Convert")).toBe("png")
  expect(header(create.init, "X-Vectr-Keep-Name")).toBe("off")
  expect(header(create.init, "X-Vectr-Domain")).toBe("https://i.tagged.icu")
  const complete = largeCalls.find((call) => call.url.endsWith("/complete"))
  expect(header(complete!.init, "X-Vectr-Name-Format")).toBeNull()
  expect(header(complete!.init, "X-Vectr-Domain")).toBeNull()
})

test("uploadFile passes options as headers", async () => {
  const opts = { expires: "7d", maxViews: 4, password: "s3cret" }
  const small = fileOf(3, "small.bin")
  configureUpload({ chunkBytes: 8 })
  const smallCalls = install(() => json(done))

  await uploadFile(small, opts, () => {})

  expect(header(smallCalls[0].init, "X-Vectr-Expires")).toBe("7d")
  expect(header(smallCalls[0].init, "X-Vectr-Max-Views")).toBe("4")
  expect(header(smallCalls[0].init, "X-Vectr-Password")).toBe("s3cret")

  const large = fileOf(10, "large.bin")
  configureUpload({ chunkBytes: 4 })
  const largeCalls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [0, 1, 2] })
    if (url.endsWith("/complete")) return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await uploadFile(large, opts, () => {})

  const create = largeCalls[0]
  expect(header(create.init, "X-Vectr-Expires")).toBe("7d")
  expect(header(create.init, "X-Vectr-Max-Views")).toBe("4")
  expect(header(create.init, "X-Vectr-Password")).toBe("s3cret")
  const complete = largeCalls.find((call) => call.url.endsWith("/complete"))
  expect(complete).toBeDefined()
  expect(header(complete!.init, "X-Vectr-Expires")).toBeNull()
  expect(header(complete!.init, "X-Vectr-Password")).toBeNull()
})

test("uploadFile uses a finished upload without resending", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  sessionStorage.setItem(storageKey(file), "up-old")
  const calls = install((url, init) => {
    if (methodOf(init) === "GET" && url === "/api/uploads/up-old") {
      return json({ chunkBytes: 4, received: [], done })
    }
    throw new Error(`unexpected ${methodOf(init)} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  expect(calls.map((call) => `${methodOf(call.init)} ${call.url}`)).toEqual(["GET /api/uploads/up-old"])
  expect(sessionStorage.getItem(storageKey(file))).toBeNull()
})

test("uploadFile continues an interrupted upload", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  sessionStorage.setItem(storageKey(file), "up-old")
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "GET" && url === "/api/uploads/up-old") return json({ chunkBytes: 4, received: [0] })
    if (method === "PUT") return new Response(null, { status: 204 })
    if (method === "POST" && url === "/api/uploads/up-old/complete") return json(done)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  expect(calls.map((call) => `${methodOf(call.init)} ${call.url}`)).toEqual([
    "GET /api/uploads/up-old",
    "PUT /api/uploads/up-old/1",
    "PUT /api/uploads/up-old/2",
    "POST /api/uploads/up-old/complete",
  ])
})

test("uploadFile treats an already finished piece as done", async () => {
  const file = fileOf(10)
  configureUpload({ chunkBytes: 4 })
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET" && url === "/api/uploads/up1") {
      const gets = calls.filter((call) => methodOf(call.init) === "GET" && call.url === url).length
      if (gets === 1) return json({ chunkBytes: 4, received: [] })
      return json({ chunkBytes: 4, received: [], done })
    }
    if (method === "PUT" && url === "/api/uploads/up1/0") {
      return json({ error: "This upload is already finished." }, 409)
    }
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  expect(calls.map((call) => `${methodOf(call.init)} ${call.url}`)).toEqual([
    "POST /api/uploads",
    "GET /api/uploads/up1",
    "PUT /api/uploads/up1/0",
    "GET /api/uploads/up1",
  ])
  expect(sessionStorage.getItem(storageKey(file))).toBeNull()
})

test("uploadFile retries a failed complete", async () => {
  const sleep = vi.fn(async (_ms: number) => {})
  configureUpload({ chunkBytes: 4, sleep })
  const file = fileOf(10)
  let failures = 2
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "up1", chunkBytes: 4 }, 201)
    if (method === "GET") return json({ chunkBytes: 4, received: [0, 1, 2] })
    if (url.endsWith("/complete")) {
      if (failures > 0) {
        failures -= 1
        return json({ error: "Something went wrong." }, 500)
      }
      return json(done)
    }
    throw new Error(`unexpected ${method} ${url}`)
  })

  await expect(uploadFile(file, {}, () => {})).resolves.toEqual(done)

  expect(calls.filter((call) => call.url.endsWith("/complete"))).toHaveLength(3)
  expect(sleep.mock.calls.map((call) => call[0])).toEqual([1000, 2000])
  expect(sessionStorage.getItem(storageKey(file))).toBeNull()
})

test("uploadImport forces a split upload and sends the purpose header on create", async () => {
  const file = fileOf(3, "export.zip")
  configureUpload({ chunkBytes: 8 })
  const calls = install((url, init) => {
    const method = methodOf(init)
    if (method === "POST" && url === "/api/uploads") return json({ id: "imp1", chunkBytes: 8 }, 201)
    if (method === "GET") return json({ chunkBytes: 8, received: [0] })
    if (url.endsWith("/complete")) return json({ id: 9, state: "queued" }, 202)
    throw new Error(`unexpected ${method} ${url}`)
  })

  await uploadImport(file, () => {})

  expect(calls[0].url).toBe("/api/uploads")
  expect(header(calls[0].init, "X-Vectr-Purpose")).toBe("import")
  const complete = calls.find((call) => call.url.endsWith("/complete"))
  expect(header(complete!.init, "X-Vectr-Purpose")).toBeNull()
  expect(sessionStorage.getItem(`${storageKey(file)}:import`)).toBeNull()
})
