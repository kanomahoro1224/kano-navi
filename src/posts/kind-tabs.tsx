import type { PostArchiveKind, Translator } from "@/types"
import type { MouseEvent } from "react"

import { POST_KINDS } from "./navigation"

/**
 * What the timeline lists, at its top: posts, replies, reposts or all. Each
 * is a link to its address, so it opens in a new tab as well; a plain click
 * switches the page in place.
 */
export function KindTabs({
  kind,
  href,
  onChoose,
  t,
}: {
  kind: PostArchiveKind
  href: (kind: PostArchiveKind) => string
  onChoose: (kind: PostArchiveKind) => void
  t: Translator
}) {
  const choose = (
    event: MouseEvent<HTMLAnchorElement>,
    next: PostArchiveKind,
  ) => {
    if (
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    )
      return
    event.preventDefault()
    if (next !== kind) onChoose(next)
  }
  return (
    <nav className="posts-kinds" aria-label={t("posts.kinds")}>
      {POST_KINDS.map((item) => (
        <a
          key={item}
          className="posts-kind"
          href={href(item)}
          aria-current={item === kind ? "page" : undefined}
          onClick={(event) => choose(event, item)}
        >
          {t(`posts.kind.${item}`)}
        </a>
      ))}
    </nav>
  )
}
