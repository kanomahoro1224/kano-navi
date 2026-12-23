import { CakeSlice } from "lucide-react"

/**
 * The slice of cake that marks Kano's birthday beside a date or her name.
 * Without a `label` it is decoration, as in her name's heading.
 */
export function BirthdayMark({ label }: { label?: string }) {
  return (
    <span className="birthday-mark" title={label}>
      <CakeSlice aria-hidden="true" />
      {label ? <span className="sr-only">{label}</span> : null}
    </span>
  )
}
