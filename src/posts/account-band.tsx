import type { ArchiveMonth, Locale, Translator } from "@/types"
import type { ReactNode } from "react"
import { useRef } from "react"
import { ChevronDown } from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { BilibiliLogo } from "@/site/links"
import {
  AccountAvatar,
  accountAvatar,
  PostAccountLabel,
} from "@/dashboard/components/post-wall"
import { accountSpan, archiveAccounts } from "./timeline"

function spanText(first: string | null, last: string | null) {
  if (!first || !last) return null
  return first === last ? first : `${first}–${last}`
}

interface AccountChoiceProps {
  accounts: string[]
  bilibiliAccounts: string[]
  months: readonly ArchiveMonth[]
  avatars: Record<string, string | null>
  account: string | null
  setAccount: (account: string | null) => void
  locale: Locale
  t: Translator
}

interface AccountCard {
  key: string
  handle: string | null
  name: ReactNode
  portrait: ReactNode
  years: string | null
  total: number
  pressed: boolean
  disabled: boolean
}

/**
 * The archive's accounts, All first: the years each one's posts span and how
 * many there are, an account's with its portrait. Every kind lists the same
 * accounts; one without items of the kind shown counts 0 and cannot be
 * chosen unless it is the chosen one.
 */
function accountCards({
  accounts,
  bilibiliAccounts,
  months,
  avatars,
  account,
  t,
}: AccountChoiceProps): AccountCard[] {
  const all = accountSpan(months, null)
  const chosen = account?.toLowerCase() ?? null
  return [
    {
      key: "",
      handle: null,
      name: t("posts.allAccounts"),
      portrait: null,
      years: spanText(all.first, all.last),
      total: all.total,
      pressed: !chosen,
      disabled: false,
    },
    ...archiveAccounts(accounts, bilibiliAccounts).map((item) => {
      const url = accountAvatar(
        item.bilibili ? "bilibili" : "x",
        item.handle,
        avatars,
      )
      const span = accountSpan(months, item.handle.toLowerCase())
      const pressed = chosen === item.handle.toLowerCase()
      return {
        key: item.handle.toLowerCase(),
        handle: item.handle,
        name: <PostAccountLabel account={item} />,
        portrait:
          item.bilibili && !url ? (
            <span className="posts-account-mark" aria-hidden="true">
              <BilibiliLogo />
            </span>
          ) : (
            <AccountAvatar
              key={url || ""}
              url={url || null}
              handle={item.handle}
              className="is-avatar"
            />
          ),
        years: spanText(span.first, span.last),
        total: span.total,
        pressed,
        disabled: !pressed && !span.total,
      }
    }),
  ]
}

function CardText({ card, locale }: { card: AccountCard; locale: Locale }) {
  return (
    <span className="posts-account-text">
      <span className="posts-account-name">{card.name}</span>
      <span className="posts-account-meta">
        {card.years ? <span>{card.years}</span> : null}
        <span>{new Intl.NumberFormat(locale).format(card.total)}</span>
      </span>
    </span>
  )
}

/**
 * The account cards in the wide windows' rail: choosing one filters the
 * timeline.
 */
export function AccountBand(props: AccountChoiceProps) {
  const { setAccount, locale, t } = props
  return (
    <div
      className="posts-accounts is-rail"
      role="group"
      aria-label={t("feed.filter")}
    >
      {accountCards(props).map((card) => (
        <button
          type="button"
          key={card.key}
          className={card.handle ? "posts-account" : "posts-account is-all"}
          aria-pressed={card.pressed}
          disabled={card.disabled}
          onClick={() => setAccount(card.handle)}
        >
          {card.portrait}
          <CardText card={card} locale={locale} />
        </button>
      ))}
    </div>
  )
}

/**
 * Narrower windows' account filter, at the start of the month bar: the chosen
 * account's portrait, or for All the first accounts' portraits overlapping,
 * opening a menu of the same cards.
 */
export function AccountMenu(props: AccountChoiceProps) {
  const { setAccount, locale, t } = props
  const buttonRef = useRef<HTMLButtonElement>(null)
  const cards = accountCards(props)
  const chosen = cards.find((card) => card.pressed && card.handle)
  const accountsOnly = cards.filter((card) => card.handle)
  const withItems = accountsOnly.filter((card) => card.total)
  const faces = chosen
    ? [chosen]
    : (withItems.length ? withItems : accountsOnly).slice(0, 3)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          ref={buttonRef}
          type="button"
          className={`posts-account-trigger${chosen ? " is-chosen" : ""}`}
          aria-label={t("feed.filter")}
          title={t("feed.filter")}
        >
          <span className="posts-account-faces">
            {faces.map((card) => (
              <span key={card.key} className="posts-account-face">
                {card.portrait}
              </span>
            ))}
          </span>
          <ChevronDown aria-hidden="true" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="posts-menu posts-account-menu"
        // The bar sticks under the header: focus returns to the button
        // without the browser scrolling it into view, which would move the
        // timeline after every choice.
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          buttonRef.current?.focus({ preventScroll: true })
        }}
      >
        <DropdownMenuRadioGroup
          value={cards.find((card) => card.pressed)?.key ?? ""}
          onValueChange={(value) =>
            setAccount(cards.find((card) => card.key === value)?.handle ?? null)
          }
        >
          {cards.map((card) => (
            <DropdownMenuRadioItem
              key={card.key}
              value={card.key}
              disabled={card.disabled}
              className={`posts-menu-option posts-account-option${card.handle ? "" : " is-all"}`}
            >
              {card.portrait}
              <CardText card={card} locale={locale} />
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
