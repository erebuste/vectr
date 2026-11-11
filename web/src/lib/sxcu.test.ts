import { expect, test } from "vitest"
import { buildSxcu } from "./sxcu.ts"

test("buildSxcu", () => {
  const origin = "https://i.tagged.icu"
  const token = "tok_abc"
  const text = buildSxcu(origin, token)

  expect(text).toContain("\n")
  expect(JSON.parse(text)).toEqual({
    Version: "17.0.0",
    Name: "Vectr",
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
