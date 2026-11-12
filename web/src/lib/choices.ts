import type { Choice } from "@/components/ChoiceSelect"

// Per-upload option lists shared by Upload, Uploaders and Settings. The "" entry differs per page, so add it with withDefault.
export const nameFormatChoices: Choice[] = [
  { value: "random", label: "Random" },
  { value: "date", label: "Date" },
  { value: "filename", label: "Use file name" },
  { value: "gfycat", label: "Gfycat" },
]

export const convertChoices: Choice[] = [
  { value: "off", label: "Off" },
  { value: "png", label: "PNG" },
  { value: "jpg", label: "JPG" },
  { value: "webp", label: "WebP" },
]

export const keepNameChoices: Choice[] = [
  { value: "on", label: "On" },
  { value: "off", label: "Off" },
]

export function withDefault(label: string, choices: Choice[]): Choice[] {
  return [{ value: "", label }, ...choices]
}
