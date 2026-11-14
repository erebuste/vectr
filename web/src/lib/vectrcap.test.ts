import { expect, test } from "vitest"
import { buildVectrcap, vectrcapFilename } from "./vectrcap.ts"

test("buildVectrcap has exactly the destination fields", () => {
  const text = buildVectrcap("https://i.tagged.icu/", "tok_abc", "Phone")

  expect(JSON.parse(text)).toStrictEqual({
    format: "vectrcap-destination",
    version: 1,
    name: "Vectr — Phone",
    origin: "https://i.tagged.icu",
    token: "tok_abc",
  })
})

test("buildVectrcap falls back to Vectr for a blank uploader name", () => {
  expect(JSON.parse(buildVectrcap("https://i.tagged.icu", "t", "  ")).name).toBe("Vectr")
})

test("vectrcapFilename is a safe download name", () => {
  expect(vectrcapFilename("Phone")).toBe("vectr-phone.vectrcap")
  expect(vectrcapFilename("My Phone!")).toBe("vectr-my-phone.vectrcap")
  expect(vectrcapFilename("")).toBe("vectr.vectrcap")
})
