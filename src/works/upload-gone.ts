import { uploadLinks } from "./content.ts"
import type { Upload } from "./types.ts"
import type {
  WorksUploadsOverlay,
  WorksUploadState,
} from "./use-works-uploads.ts"

/*
 * Deleted uploads: a video is deleted when the collection lists its
 * platform as gone or this server stored it as removed. A deleted niconico
 * video or TmBox track with a Wayback copy of its page links to that copy.
 */

export type UploadLink = ReturnType<typeof uploadLinks>[number]

/** Whether the video behind one of the upload's links is deleted. */
export function linkDeleted(
  upload: Upload,
  link: UploadLink,
  stored: WorksUploadState | undefined,
) {
  return (
    Boolean(upload.gone?.includes(link.platform)) ||
    Boolean(
      stored?.videos.some(
        (video) => video.id === link.id && video.availability === "removed",
      ),
    )
  )
}

/** Whether every video of the upload is deleted. */
export function uploadDeleted(
  upload: Upload,
  stored: WorksUploadState | undefined,
) {
  const links = uploadLinks(upload)
  return (
    links.length > 0 && links.every((link) => linkDeleted(upload, link, stored))
  )
}

/**
 * Whether the list shows the deleted uploads: unless the operator turned
 * them off, so also before the overlay is read and when its read fails.
 */
export function showsDeleted(overlay: WorksUploadsOverlay | undefined) {
  return overlay?.showDeleted !== false
}

/** The uploads the list shows. */
export function listedUploads(
  uploads: Upload[],
  overlay: WorksUploadsOverlay | undefined,
) {
  return showsDeleted(overlay)
    ? uploads
    : uploads.filter(
        (upload) => !uploadDeleted(upload, overlay?.uploads[upload.id]),
      )
}

/** Where a link goes: a deleted video's Wayback copy, if any. */
export function linkHref(upload: Upload, link: UploadLink) {
  const archive =
    link.platform === "niconico" || link.platform === "tmbox"
      ? upload.archives?.[link.platform]
      : undefined
  return archive || link.href
}
