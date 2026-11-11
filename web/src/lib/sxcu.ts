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
