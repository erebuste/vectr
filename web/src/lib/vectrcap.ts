import { saveJson, sxcuDisplayName, sxcuFilename } from "./sxcu.ts"

// buildVectrcap is a VectrCap destination file: the server origin (no path) and the raw token.
export function buildVectrcap(origin: string, token: string, uploaderName = ""): string {
  return JSON.stringify(
    {
      format: "vectrcap-destination",
      version: 1,
      name: sxcuDisplayName(uploaderName),
      origin: origin.replace(/\/$/, ""),
      token,
    },
    null,
    2,
  )
}

export function vectrcapFilename(uploaderName: string): string {
  return sxcuFilename(uploaderName, "vectrcap")
}

// downloadVectrcap saves a VectrCap destination for this browser's origin. The token is not stored.
export function downloadVectrcap(token: string, uploaderName = ""): void {
  saveJson(buildVectrcap(window.location.origin, token, uploaderName), vectrcapFilename(uploaderName))
}
