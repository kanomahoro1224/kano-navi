import type { PostArchiveKind, Translator } from "@/types"
import type { MouseEvent } from "react"
import { useRef } from "react"
import { ChevronDown } from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { POST_KINDS } from "./navigation"

/**
 * What the timeline lists, at the top of the wide windows' timeline column:
 * posts, replies, reposts or all. Each is a link to its address, so it opens
 * in a new tab as well; a plain click switches the page in place.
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

/**
 * Narrower windows' kind choice, at the start of the month bar: the kind
 * shown, opening a menu of the four.
 */
export function KindMenu({
  kind,
  onChoose,
  t,
}: {
  kind: PostArchiveKind
  onChoose: (kind: PostArchiveKind) => void
  t: Translator
}) {
  const buttonRef = useRef<HTMLButtonElement>(null)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button ref={buttonRef} type="button" className="posts-kind-trigger">
          <span className="sr-only">{t("posts.kinds")}: </span>
          {t(`posts.kind.${kind}`)}
          <ChevronDown aria-hidden="true" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="posts-menu posts-kind-menu"
        // The bar sticks under the header: focus returns to the button
        // without the browser scrolling it into view.
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          buttonRef.current?.focus({ preventScroll: true })
        }}
      >
        <DropdownMenuRadioGroup
          value={kind}
          onValueChange={(value) => {
            const next = POST_KINDS.find((item) => item === value)
            if (next && next !== kind) onChoose(next)
          }}
        >
          {POST_KINDS.map((item) => (
            <DropdownMenuRadioItem
              key={item}
              value={item}
              className="posts-menu-option"
            >
              {t(`posts.kind.${item}`)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
