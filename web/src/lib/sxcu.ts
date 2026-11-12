// downloadSxcu saves a ShareX config for this browser's origin. The token is not stored.
export function downloadSxcu(token: string, filename = "vectr.sxcu"): void {
  const blob = new Blob([buildSxcu(window.location.origin, token)], { type: "application/json" })
  const url = URL.createObjectURL(blob)
  const link = document.createElement("a")
  link.href = url
  link.download = filename
  link.click()
  URL.revokeObjectURL(url)
}

// ShareX custom uploader. Authorization is the raw token. ShareX must not send X-Requested-With.
export function buildSxcu(origin: string, token: string): string {
  const root = origin.replace(/\/$/, "")
  return JSON.stringify(
    {
      Version: "17.0.0",
      Name: "Vectr",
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
