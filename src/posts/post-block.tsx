import type { Locale, MediaItem, Post, PostStatus, Translator } from "@/types"

import {
  TranslationToggle,
  useTranslatedText,
} from "@/components/translated-text"
import { ExternalLink, followCardLink } from "@/site/links"
import { PostNote } from "@/dashboard/components/post-wall"
import { dateKey } from "@/dashboard/format"
import { shownPost } from "./blocks"
import {
  StatusAvatar,
  StatusLink,
  StatusThumbs,
  StatusTime,
  statusMedia,
} from "./status-parts"

/**
 * The status a reply answers, above it: a small portrait, the author, the
 * time, two lines of wording and small thumbnails, the card following the
 * status's link. A status the pool does not hold is one line naming whom
 * the reply answers. A connector joins either to the reply's portrait.
 */
function ReplyParent({
  status,
  reference,
  locale,
  t,
  onOpenMedia,
}: {
  status: PostStatus
  /** The reply's time, which decides whether the parent's names its year. */
  reference: string
  locale: Locale
  t: Translator
  onOpenMedia: (media: MediaItem[], index: number) => void
}) {
  const wording = useTranslatedText(
    status.text || "",
    status.translations,
    status.sourceLanguage,
  )
  if (status.unavailable)
    return (
      <p className="posts-parent is-unavailable">
        <span className="posts-parent-dot" aria-hidden="true" />
        <ExternalLink className="posts-parent-missing" href={status.url}>
          {status.authorHandle
            ? t("posts.replyingTo", { handle: `@${status.authorHandle}` })
            : t("posts.replyingToPost")}
        </ExternalLink>
      </p>
    )
  return (
    <div className="posts-parent link-card" onClick={followCardLink}>
      <StatusAvatar status={status} />
      <div className="posts-parent-body">
        <p className="posts-status-head">
          <StatusLink status={status} className="posts-status-name" t={t} />
          {status.authorName && status.authorHandle ? (
            <span className="posts-status-handle">@{status.authorHandle}</span>
          ) : null}
          <span aria-hidden="true">·</span>
          <StatusTime
            value={status.publishedAt}
            reference={reference}
            locale={locale}
            t={t}
          />
          <TranslationToggle state={wording} t={t} />
        </p>
        {wording.text ? (
          <p className="posts-status-text" lang={wording.lang}>
            {wording.text}
          </p>
        ) : null}
        <StatusThumbs
          media={statusMedia(status)}
          limit={4}
          className="posts-parent-media"
          t={t}
          onOpenMedia={onOpenMedia}
        />
      </div>
    </div>
  )
}

/**
 * A post, or an own thread oldest post first, as the archive shows it. A
 * reply opens with the status it answers; a thread's later posts show only
 * their time (with the date when the thread has run past its first day),
 * joined to the first by a connector.
 */
export function PostBlock({
  posts,
  avatarUrl,
  accountAvatars,
  locale,
  now,
  t,
  onOpenMedia,
}: {
  posts: Post[]
  avatarUrl: string | null
  accountAvatars?: Record<string, string | null>
  locale: Locale
  now: number
  t: Translator
  onOpenMedia: (media: MediaItem[], index: number) => void
}) {
  const firstDay = dateKey(posts[0].publishedAt)
  return (
    <div className={`posts-block${posts.length > 1 ? " is-thread" : ""}`}>
      {posts.map((post, index) => {
        const parent =
          index === 0 && post.kind === "reply" ? post.replyTo : null
        return (
          <div
            key={post.id}
            className={`posts-block-item${index ? " is-follow" : ""}${parent ? " is-reply" : ""}`}
            data-post-id={post.id}
          >
            {parent ? (
              <ReplyParent
                status={parent}
                reference={post.publishedAt}
                locale={locale}
                t={t}
                onOpenMedia={onOpenMedia}
              />
            ) : null}
            <PostNote
              post={shownPost(post)}
              avatarUrl={avatarUrl}
              accountAvatars={accountAvatars}
              absoluteTime={
                index && dateKey(post.publishedAt) !== firstDay ? true : "clock"
              }
              clamp={false}
              locale={locale}
              now={now}
              t={t}
              onOpenMedia={onOpenMedia}
            />
          </div>
        )
      })}
    </div>
  )
}
