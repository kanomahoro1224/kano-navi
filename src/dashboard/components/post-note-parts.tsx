import type { Locale, Post, Translator } from "@/types"
import {
  ArrowUpRight,
  Heart,
  Link2Off,
  MessageCircle,
  MessageSquareOff,
  Repeat2,
} from "lucide-react"

import { ExternalLink } from "@/site/links"
import { formatCompact } from "../format"

/**
 * The end of a post card's head: the arrow to the post's own page, or, for
 * a post X no longer has (no page), a quiet Deleted mark in its place.
 */
export function PostOpenLink({
  href,
  label,
  t,
}: {
  href: string | null
  label: string
  t: Translator
}) {
  if (!href) return <DeletedMark title={t("feed.deletedOnX")} t={t} />
  return (
    <ExternalLink
      className="post-note-open"
      href={href}
      aria-label={label}
      title={label}
    >
      <ArrowUpRight aria-hidden="true" />
    </ExternalLink>
  )
}

/** The quiet Deleted mark of a post, quote or repost X no longer has. */
export function DeletedMark({ title, t }: { title: string; t: Translator }) {
  return (
    <span className="post-note-deleted" title={title}>
      <Link2Off aria-hidden="true" />
      {t("feed.deleted")}
    </span>
  )
}

/**
 * A quoted post the source names but does not carry: a placeholder that
 * links to its page, or, when X no longer has it (no href), the Deleted mark.
 */
export function UnavailableQuote({
  href,
  t,
}: {
  href: string | null
  t: Translator
}) {
  const content = (
    <>
      <MessageSquareOff aria-hidden="true" />
      <span>{t("feed.quoteUnavailable")}</span>
    </>
  )
  if (!href)
    return (
      <p className="post-quote is-unavailable">
        {content}
        <DeletedMark title={t("feed.deletedOnX")} t={t} />
      </p>
    )
  return (
    <ExternalLink className="post-quote is-unavailable" href={href}>
      {content}
      <ArrowUpRight aria-hidden="true" />
    </ExternalLink>
  )
}

/** An X post's reply, repost and like counts as last collected. */
export function Engagement({
  post,
  locale,
  t,
}: {
  post: Post
  locale: Locale
  t: Translator
}) {
  const items = [
    { icon: MessageCircle, value: post.replies, label: t("feed.replies") },
    { icon: Repeat2, value: post.reposts, label: t("feed.reposts") },
    { icon: Heart, value: post.likes, label: t("feed.likes") },
  ].filter((item) => Number(item.value) > 0)
  if (!items.length) return null
  return (
    <p className="post-engagement">
      {items.map(({ icon: Icon, value, label }) => (
        <span key={label} title={label}>
          <Icon aria-hidden="true" />
          <span className="sr-only">{label}</span>
          {formatCompact(value, locale)}
        </span>
      ))}
    </p>
  )
}
