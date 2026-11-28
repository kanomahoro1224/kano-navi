// Packaged upload covers: an image of one of the upload's own videos that the
// collection found and checked (an official large image where the platform
// keeps only a small thumbnail, or the archived thumbnail of a deleted
// video), read from the optional 投稿作品/upload_covers.csv and packaged into
// data/works/ like release covers.
import type { Upload, WorksMedia } from "../src/works/types.ts"

/** The video pages a packaged upload cover may name as its source. */
const sourceHosts = new Set([
  "www.youtube.com",
  "www.nicovideo.jp",
  "www.bilibili.com",
])

/** The upload a video ID belongs to. */
function uploadOfVideo(uploaded: Upload[], video: string) {
  return uploaded.find((upload) =>
    [
      upload.niconico,
      upload.bilibili,
      ...upload.youtube,
      ...upload.youtubeMembers,
    ].includes(video),
  )
}

/**
 * Gives each upload named in the table (`video`, `file`, `source_page`; the
 * collection also keeps `image_url` and a `note`, which are not published)
 * its packaged cover. The file lies in 投稿作品/covers/, the source page is
 * the page of one of the upload's own videos, and an upload has one cover.
 * `read` packages a file of the collection and returns its media.
 */
export async function attachUploadCovers(
  rows: Record<string, string>[],
  uploaded: Upload[],
  read: (relative: string) => Promise<WorksMedia>,
) {
  for (const row of rows) {
    const upload = row.video ? uploadOfVideo(uploaded, row.video) : undefined
    if (!upload)
      throw new Error(`An upload cover names no upload: ${row.video}`)
    if (upload.cover) throw new Error(`An upload has two covers: ${row.video}`)
    if (!/^covers\/[^/\\]+\.(?:jpe?g|png)$/u.test(row.file))
      throw new Error(`An upload cover lies outside covers/: ${row.file}`)
    let page: URL
    try {
      page = new URL(row.source_page)
    } catch {
      throw new Error(`An upload cover has no source page: ${row.video}`)
    }
    if (
      page.protocol !== "https:" ||
      !sourceHosts.has(page.hostname) ||
      !page.href.includes(row.video)
    )
      throw new Error(
        `An upload cover's source is not its video's page: ${row.video}`,
      )
    const media = await read(`投稿作品/${row.file}`)
    upload.cover = {
      media: media.name,
      width: media.width,
      height: media.height,
      source: page.href,
      thirdParty: false,
    }
  }
}
