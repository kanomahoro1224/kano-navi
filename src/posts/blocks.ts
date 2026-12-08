import type {
  Post,
  PostArchiveItem,
  PostRepost,
  Translations,
} from "../types.ts"

import { dateKey } from "../dashboard/format.ts"

/**
 * The post archive's timeline in blocks: a post or an own thread, oldest
 * post first, or the reposts one account made in a row on one Japan day,
 * newest first. Blocks keep the items' newest-first order.
 */
export type TimelineBlock =
  | { type: "posts"; key: string; posts: Post[] }
  | { type: "reposts"; key: string; reposts: PostRepost[] }

/** One Japan day of the timeline, newest block first. */
export interface BlockDay {
  /** `YYYY-MM-DD` in Japan time. */
  day: string
  blocks: TimelineBlock[]
}

/** One Japan month of the timeline, newest day first. */
export interface BlockMonth {
  /** `YYYY-MM` in Japan time. */
  month: string
  days: BlockDay[]
}

export function isRepost(item: PostArchiveItem): item is PostRepost {
  return item.kind === "repost"
}

/** When an item takes its place on the timeline: a repost's, or a post's. */
export function itemTime(item: PostArchiveItem) {
  return isRepost(item) ? item.repostedAt : item.publishedAt
}

/** A handle compared without "@" or case. */
function handleKey(handle: string | null | undefined) {
  return String(handle || "")
    .replace(/^@/u, "")
    .toLowerCase()
}

/** Whether `older` is the own post `newer` answers, by the same account. */
function continues(newer: Post, older: Post) {
  return (
    Boolean(newer.replyToStatusId) &&
    newer.replyToStatusId === older.id &&
    newer.source === older.source &&
    !newer.promoted &&
    !older.promoted &&
    handleKey(newer.accountHandle) === handleKey(older.accountHandle)
  )
}

/**
 * Splits newest-first archive items into blocks. A post joins the block
 * after it, as that block's new first post, when the block's first post
 * answers it from the same account: consecutive own posts each answering the
 * one before read as one thread. A repost joins the block after it when the
 * same account made it on the same Japan day.
 */
export function timelineBlocks(
  items: readonly PostArchiveItem[],
): TimelineBlock[] {
  const blocks: TimelineBlock[] = []
  for (const item of items) {
    if (!dateKey(itemTime(item))) continue
    const last = blocks.at(-1)
    if (isRepost(item)) {
      const previous = last?.type === "reposts" ? last.reposts.at(-1) : null
      if (
        last?.type === "reposts" &&
        previous &&
        handleKey(previous.accountHandle) === handleKey(item.accountHandle) &&
        dateKey(previous.repostedAt) === dateKey(item.repostedAt)
      )
        last.reposts.push(item)
      else blocks.push({ type: "reposts", key: item.id, reposts: [item] })
      continue
    }
    if (last?.type === "posts" && continues(last.posts[0], item))
      last.posts.unshift(item)
    else blocks.push({ type: "posts", key: item.id, posts: [item] })
  }
  return blocks
}

/**
 * A block's Japan day: a thread's first post's, or its reposts'. A thread
 * that runs past midnight stays under the day it began.
 */
export function blockDay(block: TimelineBlock) {
  return block.type === "posts"
    ? dateKey(block.posts[0].publishedAt)
    : dateKey(block.reposts[0].repostedAt)
}

/** How many archive items a block holds. */
export function blockSize(block: TimelineBlock) {
  return block.type === "posts" ? block.posts.length : block.reposts.length
}

/** Splits newest-first archive items into Japan months and days of blocks. */
export function groupBlocksByDay(
  items: readonly PostArchiveItem[],
): BlockMonth[] {
  const months: BlockMonth[] = []
  for (const block of timelineBlocks(items)) {
    const day = blockDay(block)
    const month = day.slice(0, 7)
    let current = months.at(-1)
    if (current?.month !== month) {
      current = { month, days: [] }
      months.push(current)
    }
    const last = current.days.at(-1)
    if (last?.day === day) last.blocks.push(block)
    else current.days.push({ day, blocks: [block] })
  }
  return months
}

/** One @handle a reply opens with, as X adds it, and the space after. */
const leadingMention = /^\s*@([A-Za-z0-9_]{1,15})(?:\s+|$)/u

/**
 * Wording without the @mentions it opens with; later mentions stay. With
 * `only`, it drops just the opening mentions of that handle (compared
 * without case), stopping at the first other one.
 */
export function stripLeadingMentions(text: string, only?: string | null) {
  let rest = text
  for (;;) {
    const match = leadingMention.exec(rest)
    if (!match || (only != null && handleKey(match[1]) !== handleKey(only)))
      return rest
    rest = rest.slice(match[0].length)
  }
}

/**
 * A post as the archive shows it. A reply to another account drops the
 * @mentions its wording and translations open with, since its parent names
 * whom it answers. A post of an own thread drops only the mentions of its
 * own account that X adds to a reply to oneself, keeping any other mention
 * its author opened with.
 */
export function shownPost<T extends Omit<Post, "replyTo">>(post: T): T {
  if (post.kind !== "reply" && !post.replyToStatusId) return post
  const only = post.kind === "reply" ? null : handleKey(post.accountHandle)
  if (only === "") return post
  const text = stripLeadingMentions(post.text || "", only)
  if (text === post.text) return post
  let translations: Translations | undefined = post.translations
  if (translations) {
    translations = {}
    for (const [locale, translation] of Object.entries(post.translations!))
      if (translation)
        translations[locale as keyof Translations] = {
          ...translation,
          text: stripLeadingMentions(translation.text, only),
        }
  }
  return { ...post, text, translations }
}
