import { useRef, useState } from "react"
import { CakeSlice, ChevronLeft, ChevronRight } from "lucide-react"

import { useImageFailure } from "@/components/fallback-image"
import { cdnUrl } from "@/lib/cdn"
import { mediaSrcSet } from "@/lib/media"
import { cn } from "@/lib/utils"
import { ExternalLink, followCardLink } from "@/site/links"
import type { Locale, Post, Translator } from "@/types"
import {
  birthdayTimeline,
  dayLeft,
  readyPostUrl,
  sleighPostUrl,
  type BirthdayPicture,
  type BirthdayScene,
} from "../birthday"
import { formatJapanTime } from "../format"
import { BirthdaySleigh } from "./birthday-sleigh"
import { TranslatedTitle } from "./translated-title"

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

// The sleigh makes its run once per page load; coming back to the board finds
// it already parked.
let hasRun = false

/** What stands beside the sleigh in each scene: a date and a line. */
const LEADS = {
  eve: { date: "12.24", line: "birthday.eve" },
  day: { date: "12.24", line: "birthday.greeting" },
  after: { date: "12.25", line: "birthday.after" },
} as const

/**
 * The birthday's opening, on the top edge of the stage's cards. On the eve
 * the deer waits at their start; on the day the sleigh runs along them,
 * uncovering the greeting as it passes, and parks at their end; the day after
 * the deer sleeps there. The candle on the cake shows how much of the day is
 * left at `now`.
 */
export function BirthdayLead({
  scene,
  now,
  t,
}: {
  scene: BirthdayScene
  now: number
  t: Translator
}) {
  const [running, setRunning] = useState(!hasRun)
  // A page open since the eve sees it leave from where it waited.
  const [waited] = useState(scene === "eve")
  const { date, line } = LEADS[scene]
  const title = t(scene === "eve" ? "birthday.ready" : "birthday.sleigh")
  return (
    <section
      className={cn(
        "birthday-lead",
        `is-${scene}`,
        scene === "day" && running && "is-running",
        waited && "has-waited",
      )}
      aria-labelledby="birthday-greeting"
    >
      <div className="birthday-greeting">
        <p className="kicker">{date}</p>
        <h2 id="birthday-greeting">{t(line)}</h2>
      </div>
      <ExternalLink
        className="birthday-sleigh"
        href={scene === "eve" ? readyPostUrl : sleighPostUrl}
        aria-label={title}
        title={title}
        onAnimationEnd={(event) => {
          // The legs and the scarf end their own animations inside it.
          if (event.target !== event.currentTarget) return
          hasRun = true
          setRunning(false)
        }}
      >
        <BirthdaySleigh scene={scene} dayLeft={dayLeft(now)} />
      </ExternalLink>
    </section>
  )
}

/**
 * A year's picture, every one cropped to the same frame. It opens its own
 * post where the words are from another. An instance without that post has no
 * copy of it, and the words stand alone.
 */
function YearPicture({
  year,
  picture,
  t,
}: {
  year: number
  picture: BirthdayPicture
  t: Translator
}) {
  const src = cdnUrl(picture.src)
  const { failed, onError } = useImageFailure(src)
  if (failed) return null
  const image = (
    <img
      src={src}
      srcSet={mediaSrcSet(src, picture.width)}
      sizes="180px"
      alt=""
      loading="lazy"
      style={{ objectPosition: picture.focus }}
      onError={onError}
    />
  )
  if (!picture.href)
    return (
      <span className="birthday-year-picture" title={picture.credit}>
        {image}
      </span>
    )
  return (
    <ExternalLink
      className="birthday-year-picture"
      href={picture.href}
      aria-label={t("birthday.picture", { year })}
      title={picture.credit}
    >
      {image}
    </ExternalLink>
  )
}

/**
 * What Kano wrote on each birthday under a picture she posted that day, one
 * column a year, newest first.
 */
export function BirthdayYears({
  day,
  posts,
  locale,
  t,
}: {
  /** The birthday shown, as its "YYYY-MM-DD" Japan date. */
  day: string
  posts: Post[]
  locale: Locale
  t: Translator
}) {
  const listRef = useRef<HTMLOListElement>(null)
  const step = (direction: number) =>
    listRef.current?.scrollBy({
      left: direction * listRef.current.clientWidth * 0.8,
      behavior: "smooth",
    })
  return (
    <section className="birthday-years" aria-labelledby="birthday-years-title">
      <header className="birthday-years-head">
        <h2 className="kicker" id="birthday-years-title">
          {t("birthday.years")}
        </h2>
        <div className="birthday-years-nav">
          <button
            type="button"
            className="round-button"
            onClick={() => step(-1)}
            aria-label={t("birthday.later")}
            title={t("birthday.later")}
          >
            <ChevronLeft aria-hidden="true" />
          </button>
          <button
            type="button"
            className="round-button"
            onClick={() => step(1)}
            aria-label={t("birthday.earlier")}
            title={t("birthday.earlier")}
          >
            <ChevronRight aria-hidden="true" />
          </button>
        </div>
      </header>
      <ol
        ref={listRef}
        className="birthday-years-list"
        aria-labelledby="birthday-years-title"
        tabIndex={0}
      >
        {birthdayTimeline(day, posts).map(({ year, words }) => (
          <li
            key={year}
            className={`birthday-year${words ? " link-card" : " is-waiting"}`}
            onClick={words ? followCardLink : undefined}
          >
            <p className="birthday-year-head">
              <strong>{year}</strong>
              {words ? (
                <time dateTime={words.publishedAt}>
                  {formatJapanTime(words.publishedAt)}
                </time>
              ) : null}
            </p>
            {words?.picture ? (
              <YearPicture year={year} picture={words.picture} t={t} />
            ) : null}
            {words ? (
              <TranslatedTitle
                key={`${locale}-${words.url}`}
                className="birthday-year-words"
                title={words.text}
                translations={words.translations}
                sourceLanguage={words.sourceLanguage}
                href={words.url}
                t={t}
              />
            ) : (
              <span className="birthday-year-picture" aria-hidden="true">
                …
              </span>
            )}
          </li>
        ))}
      </ol>
    </section>
  )
}
