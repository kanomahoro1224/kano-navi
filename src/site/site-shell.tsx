import type { ReactNode } from "react"
import { useEffect, useRef, useState } from "react"
import { ArrowUp, ArrowUpRight, Check, Info } from "lucide-react"

import { useAppSettings } from "@/app-settings"
import { FallbackImage } from "@/components/fallback-image"
import { PreferenceControls } from "@/components/preference-controls"
import { isBirthday } from "@/lib/birthday"
import { cdnUrl } from "@/lib/cdn"
import { tokyoClock, tokyoDay } from "@/lib/tokyo-time"
import { useMainlandSite } from "@/lib/visitor-region"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { BirthdayCrown } from "./birthday-crown"
import { KanoSeal } from "./kano-seal"
import { ExternalLink } from "./links"
import { NoticeDialog } from "./site-notice"
import "./site.css"

export type PublicPage =
  "board" | "posts" | "history" | "works" | "lineblog" | "about"

const pages: { id: PublicPage; href: string; labelKey: string }[] = [
  { id: "board", href: "/", labelKey: "nav.now" },
  { id: "posts", href: "/posts", labelKey: "posts.label" },
  { id: "works", href: "/works", labelKey: "works.label" },
  { id: "history", href: "/journey", labelKey: "history.eyebrow" },
  { id: "lineblog", href: "/lineblog", labelKey: "lineblog.label" },
  { id: "about", href: "/about", labelKey: "about.label" },
]

/** The build's avatar, on the advertised CDN base when there is one. */
function defaultAvatar() {
  return cdnUrl("/assets/kano-avatar.jpg")
}

/** The time, as each minute starts and when the page is seen again. */
function useMinute() {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    let timer: number
    const tick = () => {
      window.clearTimeout(timer)
      setNow(Date.now())
      timer = window.setTimeout(tick, 60000 - (Date.now() % 60000) + 50)
    }
    timer = window.setTimeout(tick, 60000 - (Date.now() % 60000) + 50)
    document.addEventListener("visibilitychange", tick)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener("visibilitychange", tick)
    }
  }, [])
  return now
}

/** Minute-aligned Japan clock: every time on the site is Japan time. */
function JapanClock() {
  const { t } = useAppSettings()
  const now = useMinute()
  return (
    <span className="site-clock" title={t("header.japanTime")}>
      <span className="site-clock-zone">JST</span>
      <time dateTime={new Date(now).toISOString()}>{tokyoClock(now)}</time>
    </span>
  )
}

/** Her portrait's crown while it is her birthday in Japan. */
function BrandCrown() {
  const now = useMinute()
  return isBirthday(tokyoDay(now)) ? <BirthdayCrown /> : null
}

function useScrolled() {
  const [scrolled, setScrolled] = useState(false)
  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 4)
    onScroll()
    window.addEventListener("scroll", onScroll, { passive: true })
    return () => window.removeEventListener("scroll", onScroll)
  }, [])
  return scrolled
}

/** Narrow screens fold the page links into the seal button. */
function PageMenu({ page }: { page: PublicPage }) {
  const { t } = useAppSettings()
  const buttonRef = useRef<HTMLButtonElement>(null)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          ref={buttonRef}
          type="button"
          className="site-menu-button"
          aria-label={t("header.pages")}
        >
          <KanoSeal />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className="site-page-menu"
        // Focus returns to the button without the browser scrolling it into
        // view, which would move the page under the sticky header. Opening
        // another page removes the button, and that page takes the focus.
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          buttonRef.current?.focus({ preventScroll: true })
        }}
      >
        {pages.map((item) => (
          <DropdownMenuItem asChild key={item.id}>
            <a
              href={item.href}
              aria-current={item.id === page ? "page" : undefined}
            >
              {t(item.labelKey)}
              {item.id === page ? <Check aria-hidden="true" /> : null}
            </a>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function SiteHeader({
  page,
  avatarUrl,
}: {
  page: PublicPage
  avatarUrl?: string | null
}) {
  const { t } = useAppSettings()
  const scrolled = useScrolled()
  return (
    <header className={`site-header${scrolled ? " is-scrolled" : ""}`}>
      <div className="site-header-inner">
        <a
          className="site-brand"
          href="/"
          aria-label={t(page === "board" ? "header.backToTop" : "history.back")}
        >
          <FallbackImage
            src={avatarUrl}
            alt=""
            fallback={<FallbackImage src={defaultAvatar()} alt="" />}
          />
          {/* The board's profile card already wears one. */}
          {page === "board" ? null : <BrandCrown />}
          <span className="site-brand-copy">
            <strong>{t("site.name")}</strong>
            <small>{t("header.unofficial")}</small>
          </span>
        </a>
        <nav className="site-pages" aria-label={t("header.pages")}>
          {pages.map((item) => (
            <a
              key={item.id}
              href={item.href}
              aria-current={item.id === page ? "page" : undefined}
            >
              {t(item.labelKey)}
            </a>
          ))}
        </nav>
        <div className="site-header-end">
          <JapanClock />
          <PreferenceControls />
          <PageMenu page={page} />
        </div>
      </div>
    </header>
  )
}

/** The mainland China site stays reachable after its notice is dismissed. */
function MainlandSiteLink() {
  const { t } = useAppSettings()
  const site = useMainlandSite()
  if (!site) return null
  return (
    <p className="site-footer-mirror">
      <ExternalLink href={site.mirrorUrl}>
        {t("footer.mainlandSite")}
        <ArrowUpRight aria-hidden="true" />
      </ExternalLink>
    </p>
  )
}

/**
 * The shared footer: one line saying the site is fan-made and unaffiliated,
 * then two icons: Notes, which opens the site's notice in a dialog, and Back
 * to top. The header holds the pages.
 */
export function SiteFooter({ topHref = "#top" }: { topHref?: string }) {
  const { locale, t } = useAppSettings()
  const [open, setOpen] = useState(false)
  return (
    <footer className="site-footer">
      <div className="site-footer-inner">
        <div className="site-footer-copy">
          <p className="site-footer-lead">
            <strong>{t("footer.fanMade")}</strong>
            <span className="site-footer-sep" aria-hidden="true">
              {" · "}
            </span>
            <span>{t("footer.unaffiliated")}</span>
          </p>
          {locale === "zh-CN" && <MainlandSiteLink />}
        </div>
        <div className="site-footer-links">
          <button
            type="button"
            className="round-button site-footer-notes"
            aria-haspopup="dialog"
            aria-label={t("footer.notes")}
            title={t("footer.notes")}
            onClick={() => setOpen(true)}
          >
            <Info aria-hidden="true" />
          </button>
          <a
            className="round-button"
            href={topHref}
            aria-label={t("footer.backToTop")}
            title={t("footer.backToTop")}
          >
            <ArrowUp aria-hidden="true" />
          </a>
        </div>
      </div>
      {open ? <NoticeDialog onClose={() => setOpen(false)} /> : null}
    </footer>
  )
}

export function SkipLink({
  href,
  children,
}: {
  href: string
  children: ReactNode
}) {
  return (
    <a className="skip-link" href={href}>
      {children}
    </a>
  )
}

/** Section title with a small mono kicker and optional actions. */
export function SectionTitle({
  id,
  kicker,
  title,
  children,
}: {
  id: string
  kicker?: ReactNode
  title: ReactNode
  children?: ReactNode
}) {
  return (
    <div className="section-title">
      <div className="section-title-copy">
        {kicker ? <p className="kicker">{kicker}</p> : null}
        <h2 id={id}>{title}</h2>
      </div>
      {children ? (
        <div className="section-title-actions">{children}</div>
      ) : null}
    </div>
  )
}

export function EmptyNote({
  title,
  hint,
  children,
}: {
  title: ReactNode
  hint?: ReactNode
  children?: ReactNode
}) {
  return (
    <div className="empty-note">
      <p className="empty-note-title">{title}</p>
      {hint ? <p className="empty-note-hint">{hint}</p> : null}
      {children}
    </div>
  )
}

export function Placeholder({ lines = 3 }: { lines?: number }) {
  return (
    <div className="placeholder" aria-hidden="true">
      {Array.from({ length: lines }, (_, index) => (
        <span key={index} style={{ width: `${94 - index * 13}%` }} />
      ))}
    </div>
  )
}
