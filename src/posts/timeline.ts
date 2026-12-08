import type { ArchiveMonth } from "../types.ts"

/** A month's posts for one account (its lowercase handle), or all of them. */
export function monthCount(month: ArchiveMonth, filter: string | null) {
  return filter ? month.counts[filter] || 0 : month.total
}

/**
 * The quartiles of the months that hold posts: the counts at which the
 * activity map's cells step from level 1 up to 2, 3 and 4.
 */
export function activityScale(counts: readonly number[]) {
  const held = counts.filter((count) => count > 0).sort((a, b) => a - b)
  if (!held.length) return []
  return [0.25, 0.5, 0.75].map(
    (share) => held[Math.round(share * (held.length - 1))],
  )
}

/**
 * How dark a month's cell is in the activity map: 0 for none, then 1–4 by the
 * quartile it falls in, so each shade covers about a quarter of the months
 * whether the account posts a few times a month or every day.
 */
export function activityLevel(count: number, scale: readonly number[]) {
  if (count <= 0) return 0
  return 1 + scale.filter((step) => count >= step).length
}

/** One year row of the activity map, January first. */
export interface ActivityYear {
  year: number
  /** Twelve counts; null for a month after the newest one. */
  months: (number | null)[]
  total: number
}

/**
 * The activity map's rows, newest year first, from the first year holding any
 * post to the newest month's year. Every account shares the same years, so
 * the map keeps its shape as the filter changes.
 */
export function activityYears(
  months: readonly ArchiveMonth[],
  filter: string | null,
): ActivityYear[] {
  if (!months.length) return []
  const counts = new Map(
    months.map((month) => [month.month, monthCount(month, filter)]),
  )
  const first = Number(months[0].month.slice(0, 4))
  const newest = months.at(-1)!.month
  const last = Number(newest.slice(0, 4))
  const rows: ActivityYear[] = []
  for (let year = last; year >= first; year -= 1) {
    const row = Array.from({ length: 12 }, (_, index) => {
      const key = `${year}-${String(index + 1).padStart(2, "0")}`
      return key > newest ? null : counts.get(key) || 0
    })
    rows.push({
      year,
      months: row,
      total: row.reduce<number>((sum, count) => sum + (count || 0), 0),
    })
  }
  return rows
}

/** The X accounts the posts page lists before the Bilibili accounts. */
const X_BEFORE_BILIBILI = 2

/**
 * The posts page's accounts in order: the first two X accounts, the board's
 * own, then the Bilibili accounts, then the other X accounts.
 */
export function archiveAccounts(
  xAccounts: readonly string[],
  bilibiliAccounts: readonly string[],
) {
  const x = xAccounts.map((handle) => ({ handle, bilibili: false }))
  return [
    ...x.slice(0, X_BEFORE_BILIBILI),
    ...bilibiliAccounts.map((handle) => ({ handle, bilibili: true })),
    ...x.slice(X_BEFORE_BILIBILI),
  ]
}

/** An account's posts in the archive and the years they span. */
export interface AccountSpan {
  total: number
  first: string | null
  last: string | null
}

export function accountSpan(
  months: readonly ArchiveMonth[],
  filter: string | null,
): AccountSpan {
  let total = 0
  let first: string | null = null
  let last: string | null = null
  for (const month of months) {
    const count = monthCount(month, filter)
    if (!count) continue
    total += count
    first ??= month.month.slice(0, 4)
    last = month.month.slice(0, 4)
  }
  return { total, first, last }
}

/**
 * The month a timeline should open on for an account: the given month when it
 * holds the account's posts, else the nearest earlier one that does, else
 * the account's newest month. Null when the account has no posts at all.
 */
export function nearestMonth(
  months: readonly ArchiveMonth[],
  month: string | null,
  filter: string | null,
) {
  const held = months.filter((entry) => monthCount(entry, filter) > 0)
  if (!held.length) return null
  if (!month) return held.at(-1)!.month
  return held.findLast((entry) => entry.month <= month)?.month ?? held[0].month
}
