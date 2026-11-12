import { expect, test } from "vitest"
import { buildSxcu, sxcuDisplayName, sxcuFilename } from "./sxcu.ts"

test("buildSxcu", () => {
  const origin = "https://i.tagged.icu"
  const token = "tok_abc"
  const text = buildSxcu(origin, token, sxcuDisplayName("Phone"))

  expect(text).toContain("\n")
  expect(JSON.parse(text)).toEqual({
    Version: "17.0.0",
    Name: "Vectr — Phone",
    DestinationType: "ImageUploader, TextUploader, FileUploader",
    RequestMethod: "POST",
    RequestURL: "https://i.tagged.icu/api/upload",
    Headers: { Authorization: "tok_abc" },
    Body: "MultipartFormData",
    FileFormName: "file",
    URL: "{json:url}",
    ErrorMessage: "{json:error}",
  })
})

test("sxcuDisplayName distinguishes uploaders and falls back to Vectr", () => {
  expect(sxcuDisplayName("Phone")).toBe("Vectr — Phone")
  expect(sxcuDisplayName("  Phone  ")).toBe("Vectr — Phone")
  expect(sxcuDisplayName("")).toBe("Vectr")
  expect(sxcuDisplayName("   ")).toBe("Vectr")
})

test("sxcuFilename is a safe download name", () => {
  expect(sxcuFilename("Phone")).toBe("vectr-phone.sxcu")
  expect(sxcuFilename("My Phone!")).toBe("vectr-my-phone.sxcu")
  expect(sxcuFilename("***")).toBe("vectr.sxcu")
  expect(sxcuFilename("")).toBe("vectr.sxcu")
})
