import { FallbackImage } from "@/components/fallback-image"
import type { Translator } from "@/types"
import { fallbackProfile } from "../content"
import { BirthdayWear } from "./birthday-wear"

/**
 * Kano's portrait on the profile card, falling back to the site's own and
 * then to its empty frame. On her birthday it wears a crown and a sash and
 * is the button that lets the balloons up: `release` does so, and is null on
 * every other day.
 */
export function ProfilePortrait({
  avatarUrl,
  release,
  t,
}: {
  avatarUrl: string | null | undefined
  release: (() => void) | null
  t: Translator
}) {
  const avatar = (
    <FallbackImage
      className="profile-avatar"
      src={avatarUrl}
      alt=""
      fallback={
        <FallbackImage
          className="profile-avatar"
          src={fallbackProfile.avatarUrl}
          alt=""
          fallback={<span className="profile-avatar" aria-hidden="true" />}
        />
      }
    />
  )
  if (!release) return <span className="profile-portrait">{avatar}</span>
  return (
    <button
      type="button"
      className="profile-portrait"
      onClick={release}
      aria-label={t("birthday.balloons")}
      title={t("birthday.balloons")}
    >
      <span className="profile-portrait-face">
        {avatar}
        <BirthdayWear />
      </span>
    </button>
  )
}
