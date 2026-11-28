// Deleted uploads: the platforms whose video the collection found deleted,
// read from the optional gone column of 投稿作品/works.csv, and from its
// archive column the Wayback copy of a deleted niconico watch page.
import type { Upload, WorksPlatform } from "../src/works/types.ts"

/** The platforms a gone list may name, in the order it is written. */
const platforms: WorksPlatform[] = ["niconico", "youtube", "bilibili"]

/** Whether the upload has a video on the platform. */
const hasVideo: Record<WorksPlatform, (upload: Upload) => boolean> = {
  niconico: (upload) => Boolean(upload.niconico),
  youtube: (upload) => upload.youtube.length + upload.youtubeMembers.length > 0,
  bilibili: (upload) => Boolean(upload.bilibili),
}

/** A Wayback capture of a niconico watch page, by its 14-digit timestamp. */
const archivedWatchPage =
  /^https:\/\/web\.archive\.org\/web\/[0-9]{14}\/https?:\/\/(?:www\.)?nicovideo\.jp\/watch\/([a-z]{2}[0-9]+)$/u

/**
 * Gives the upload its deleted platforms (`gone`, semicolon-separated, every
 * one a platform the upload has a video on; youtube covers its members-only
 * videos too) and the Wayback copy of its deleted niconico video's watch
 * page (`archive`, only with niconico gone). Anything else stops packaging.
 */
export function markGone(
  upload: Upload,
  row: { gone?: string; archive?: string },
) {
  const named = (row.gone ?? "")
    .split(";")
    .map((item) => item.trim())
    .filter(Boolean)
  for (const platform of named) {
    if (!platforms.includes(platform as WorksPlatform))
      throw new Error(`Unknown deleted platform: ${upload.song} ${platform}`)
    if (!hasVideo[platform as WorksPlatform](upload))
      throw new Error(
        `A deleted platform has no video: ${upload.song} ${platform}`,
      )
  }
  if (new Set(named).size !== named.length)
    throw new Error(`A deleted platform is named twice: ${upload.song}`)
  const gone = platforms.filter((platform) => named.includes(platform))
  const archive = (row.archive ?? "").trim()
  if (archive) {
    if (!gone.includes("niconico"))
      throw new Error(
        `An archive needs a deleted niconico video: ${upload.song}`,
      )
    if (archivedWatchPage.exec(archive)?.[1] !== upload.niconico)
      throw new Error(
        `An archive is not a Wayback copy of the upload's niconico page: ${upload.song}`,
      )
  }
  if (gone.length) upload.gone = gone
  if (archive) upload.archives = { niconico: archive }
}
