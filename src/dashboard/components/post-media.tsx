import type { MediaItem, Post, Translator } from "@/types"
import type { CSSProperties } from "react"
import { ImageOff, Play } from "lucide-react"

import { ExternalLink } from "@/site/links"
import { mediaSrcSet } from "@/lib/media"

// A post's images fill a card of the post grid or the posts page's column;
// a lone image can take the whole card.
export const POST_MEDIA_SIZES =
  "(max-width: 640px) 100vw, (max-width: 1200px) 34vw, 420px"

/** A video's or GIF's still, which opens its post on X instead of the viewer. */
export function isPlayable(item: Pick<MediaItem, "kind">) {
  return item.kind === "video" || item.kind === "gif"
}

/** The accessible name of a video's or GIF's link. */
export function playLabel(item: Pick<MediaItem, "kind">, t: Translator) {
  return t(item.kind === "gif" ? "feed.playGif" : "feed.playVideo")
}

/** A set for the viewer, its videos and GIFs without a cached file linked. */
export function linkedMedia(
  media: MediaItem[],
  href: string | null,
): MediaItem[] {
  if (!href) return media
  return media.map((item) =>
    isPlayable(item) && !item.videoUrl ? { ...item, href } : item,
  )
}

/** The mark over a video's or GIF's still: a play button or a GIF tag. */
export function MediaKindMark({ kind }: { kind?: MediaItem["kind"] }) {
  if (kind === "video")
    return (
      <span className="media-kind-mark is-video" aria-hidden="true">
        <Play />
      </span>
    )
  if (kind === "gif")
    return (
      <span className="media-kind-mark is-gif" aria-hidden="true">
        GIF
      </span>
    )
  return null
}

/** One image in the viewer; cached videos and GIFs play there. */
export function PostMediaView({
  item,
  t,
}: {
  item: Pick<
    MediaItem,
    "url" | "alt" | "kind" | "href" | "videoUrl" | "width" | "height"
  >
  t: Translator
}) {
  if (item.videoUrl && isPlayable(item)) {
    const gif = item.kind === "gif"
    return (
      <video
        key={item.videoUrl}
        src={item.videoUrl}
        poster={item.url || undefined}
        width={item.width ?? undefined}
        height={item.height ?? undefined}
        aria-label={item.alt || playLabel(item, t)}
        controls={!gif}
        loop={gif}
        muted={gif}
        autoPlay
        playsInline
        preload="metadata"
      />
    )
  }
  const image = <img src={item.url || undefined} alt={item.alt || ""} />
  return item.href && isPlayable(item) ? (
    <ExternalLink
      className="media-dialog-play"
      href={item.href}
      aria-label={playLabel(item, t)}
    >
      {image}
      <MediaKindMark kind={item.kind} />
    </ExternalLink>
  ) : (
    image
  )
}

/** Ready local media can open in the viewer; anything else stays labelled. */
export function postMedia(post: Omit<Post, "replyTo">): MediaItem[] {
  if (Array.isArray(post.media) && post.media.length) return post.media
  return post.mediaUrl
    ? [
        {
          id: null,
          url: post.mediaUrl,
          status: post.mediaStatus || "ready",
          sourceUrl: null,
        },
      ]
    : []
}

const MEDIA_TILES = 4
const LONE_WIDEST = 2
const LONE_TALLEST_BOARD = 1
const LONE_TALLEST_FULL = 3 / 4

/** A lone image's frame, or null when its size is unknown. */
export function loneImageFrame(
  item: Pick<MediaItem, "width" | "height">,
  tallest: number,
): { ratio: number; letterboxed: boolean } | null {
  if (!item.width || !item.height || item.width <= 0 || item.height <= 0)
    return null
  const natural = item.width / item.height
  const ratio = Math.min(LONE_WIDEST, Math.max(tallest, natural))
  return { ratio, letterboxed: Math.abs(ratio - natural) / natural > 0.02 }
}

/** A post's or a full quote's images, with "+N" on the fourth for the rest. */
export function MediaGrid({
  media,
  href,
  full,
  sizes,
  openLabel,
  onOpenMedia,
  t,
}: {
  media: MediaItem[]
  href: string | null
  full: boolean
  sizes: string
  openLabel: string
  onOpenMedia: (media: MediaItem[], index: number) => void
  t: Translator
}) {
  if (!media.length) return null
  const ready = media.filter((item) => item.url)
  const shown = media.slice(0, MEDIA_TILES)
  const hidden = media.length - shown.length
  const lone =
    shown.length === 1 && shown[0].url
      ? loneImageFrame(shown[0], full ? LONE_TALLEST_FULL : LONE_TALLEST_BOARD)
      : null
  return (
    <div
      className={`post-note-media count-${shown.length}${lone ? " is-fitted" : ""}${lone?.letterboxed ? " is-letterboxed" : ""}`}
      style={
        lone ? ({ "--media-ratio": lone.ratio } as CSSProperties) : undefined
      }
    >
      {shown.map((item, index) => {
        if (!item.url)
          return (
            <span key={item.id || index} className="post-note-missing">
              <ImageOff aria-hidden="true" />
              <span>{t("media.unavailable")}</span>
            </span>
          )
        const more = hidden > 0 && index === shown.length - 1
        const content = (
          <>
            {lone?.letterboxed ? (
              <img
                className="post-media-backdrop"
                src={item.url}
                srcSet={mediaSrcSet(item.url, item.width)}
                sizes={sizes}
                alt=""
                aria-hidden="true"
                loading="lazy"
              />
            ) : null}
            <img
              src={item.url}
              srcSet={mediaSrcSet(item.url, item.width)}
              sizes={sizes}
              width={item.width ?? undefined}
              height={item.height ?? undefined}
              alt={item.alt || ""}
              loading="lazy"
            />
            <MediaKindMark kind={item.kind} />
            {more ? (
              <span className="post-media-more" aria-hidden="true">
                +{hidden}
              </span>
            ) : null}
          </>
        )
        return href && item.href && isPlayable(item) && !more ? (
          <ExternalLink
            className="media-opener is-playable"
            key={item.id || item.url}
            href={href}
            aria-label={`${playLabel(item, t)} ${index + 1}`}
          >
            {content}
          </ExternalLink>
        ) : (
          <button
            className="media-opener"
            type="button"
            key={item.id || item.url}
            onClick={() => onOpenMedia(ready, ready.indexOf(item))}
            aria-label={`${openLabel} ${index + 1}`}
          >
            {content}
          </button>
        )
      })}
    </div>
  )
}
