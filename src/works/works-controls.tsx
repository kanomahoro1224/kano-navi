import type { Translator } from "@/types"
import type { ReactNode } from "react"
import {
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  Check,
  Search,
} from "lucide-react"

export type Order = "newest" | "oldest"

/**
 * Newest or oldest first, as one icon at the end of the toolbar that flips
 * it; every section starts with the newest.
 */
export function OrderToggle({
  order,
  onChange,
  t,
}: {
  order: Order
  onChange: (order: Order) => void
  t: Translator
}) {
  const Icon = order === "newest" ? ArrowDownWideNarrow : ArrowUpNarrowWide
  const current = `${t("works.order")}: ${t(`works.order.${order}`)}`
  return (
    <button
      type="button"
      className="round-button works-order"
      aria-label={current}
      title={current}
      onClick={() => onChange(order === "newest" ? "oldest" : "newest")}
    >
      <Icon aria-hidden="true" />
    </button>
  )
}

/**
 * A filter's choices as one track, each with how many records the list shows
 * once it is picked; the chosen one is inked.
 */
export function FilterButtons<T extends string>({
  label,
  options,
  value,
  onChange,
  name,
  count,
  t,
}: {
  label: string
  options: readonly T[]
  value: T
  onChange: (value: T) => void
  /** The message key of an option other than "all". */
  name: (option: T) => string
  count: (option: T) => number
  t: Translator
}) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map((option) => (
        <button
          key={option}
          type="button"
          aria-pressed={value === option}
          onClick={() => onChange(option)}
        >
          {option === "all" ? t("common.all") : t(name(option))}
          <small>{count(option)}</small>
        </button>
      ))}
    </div>
  )
}

/**
 * A narrowing that adds to the others, drawn as a check box so it does not
 * read as one more choice of the filter track.
 */
export function FilterFlag({
  on,
  onChange,
  count,
  children,
}: {
  on: boolean
  onChange: (on: boolean) => void
  /** How many records the list shows with this flag on. */
  count: number
  children: ReactNode
}) {
  return (
    <button
      type="button"
      className="works-flag"
      aria-pressed={on}
      onClick={() => onChange(!on)}
    >
      <span className="works-flag-box" aria-hidden="true">
        <Check />
      </span>
      {children}
      <small>{count}</small>
    </button>
  )
}

export function SearchBox({
  value,
  onChange,
  label,
}: {
  value: string
  onChange: (value: string) => void
  label: string
}) {
  return (
    <label className="works-search">
      <Search aria-hidden="true" />
      <span className="sr-only">{label}</span>
      <input
        type="search"
        value={value}
        placeholder={label}
        onChange={(event) => onChange(event.target.value)}
      />
    </label>
  )
}
