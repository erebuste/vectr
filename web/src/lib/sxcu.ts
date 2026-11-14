// sxcuDisplayName is the ShareX config name. Two uploaders must not both be called Vectr.
export function sxcuDisplayName(uploaderName: string): string {
  const trimmed = uploaderName.trim()
  return trimmed === "" ? "Vectr" : `Vectr — ${trimmed}`
}

// sxcuFilename is a safe download name built from the uploader name.
export function sxcuFilename(uploaderName: string, ext = "sxcu"): string {
  const safe = uploaderName
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
  return safe === "" ? `vectr.${ext}` : `vectr-${safe}.${ext}`
}

// downloadSxcu saves a ShareX config for this browser's origin. The token is not stored.
export function downloadSxcu(token: string, uploaderName = ""): void {
  saveJson(buildSxcu(window.location.origin, token, sxcuDisplayName(uploaderName)), sxcuFilename(uploaderName))
}

// saveJson has the browser download text as a JSON file called filename.
export function saveJson(text: string, filename: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: "application/json" }))
  const link = document.createElement("a")
  link.href = url
  link.download = filename
  link.click()
  URL.revokeObjectURL(url)
}

// ShareX custom uploader. Authorization is the raw token. ShareX must not send X-Requested-With.
export function buildSxcu(origin: string, token: string, name = "Vectr"): string {
  const root = origin.replace(/\/$/, "")
  return JSON.stringify(
    {
      Version: "17.0.0",
      Name: name,
      DestinationType: "ImageUploader, TextUploader, FileUploader",
      RequestMethod: "POST",
      RequestURL: `${root}/api/upload`,
      Headers: { Authorization: token },
      Body: "MultipartFormData",
      FileFormName: "file",
      URL: "{json:url}",
      ErrorMessage: "{json:error}",
    },
    null,
    2,
  )
}
