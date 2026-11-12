import { cn } from "cn"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

export type Choice = { value: string; label: string }

// A shadcn Select over a flat list of string choices. "" is a valid value (used for "Default").
export function ChoiceSelect({
  id,
  value,
  onValueChange,
  choices,
  size,
  className,
  disabled,
  "aria-label": ariaLabel,
  "aria-invalid": ariaInvalid,
}: {
  id?: string
  value: string
  onValueChange: (value: string) => void
  choices: Choice[]
  size?: "sm" | "default"
  className?: string
  disabled?: boolean
  "aria-label"?: string
  "aria-invalid"?: boolean
}) {
  return (
    <Select
      items={choices}
      value={value}
      onValueChange={(next) => onValueChange((next as string | null) ?? "")}
      disabled={disabled}
    >
      <SelectTrigger id={id} size={size} aria-label={ariaLabel} aria-invalid={ariaInvalid} className={cn("w-full", className)}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {choices.map((choice) => (
            <SelectItem key={choice.value} value={choice.value}>
              {choice.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}
