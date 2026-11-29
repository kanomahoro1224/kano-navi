import assert from "node:assert/strict"
import fs from "node:fs/promises"
import test from "node:test"

import {
  isBilibiliCover,
  nicoCoversOf,
  uploadVideoRefs,
  worksVideoIndex,
} from "../scripts/works-video-index.ts"
import type { Upload, WorksVideoRef } from "../src/works/types.ts"

const COVER =
  "https://i0.hdslb.com/bfs/archive/0123456789abcdef0123456789abcdef01234567.jpg"

test("the server's works index matches the packaged uploads", async () => {
  const read = async (relative: string) =>
    JSON.parse(
      await fs.readFile(new URL(`../${relative}`, import.meta.url), "utf8"),
    )
  const uploads = (await read("src/works/uploads.json")) as Upload[]
  const summary = (await read("src/works/summary.json")) as {
    updatedAt: string
  }
  const index = (await read("backend/internal/works/videos.json")) as {
    uploads: { id: string; packaged?: string; videos: WorksVideoRef[] }[]
  }
  // An upload with a packaged cover names its file for the server.
  const packaged = new Map(
    uploads.flatMap((upload) =>
      upload.cover ? [[upload.id, upload.cover.media]] : [],
    ),
  )
  assert.ok(packaged.size > 0)
  for (const upload of index.uploads)
    assert.equal(upload.packaged, packaged.get(upload.id), upload.id)
  // The only field the page's list lacks is a niconico video's packaged
  // cover, a Bilibili cover file.
  const covers = new Map<string, string>()
  for (const video of index.uploads.flatMap((upload) => upload.videos)) {
    if (!video.cover) continue
    assert.equal(video.platform, "niconico")
    assert.ok(isBilibiliCover(video.cover), video.cover)
    covers.set(video.id, video.cover)
  }
  assert.deepEqual(index, worksVideoIndex(uploads, summary.updatedAt, covers))
  assert.ok(uploads.every((upload) => upload.date <= summary.updatedAt))
})

test("an upload's videos are tried YouTube first, then niconico and Bilibili", () => {
  const upload = {
    niconico: "sm9",
    youtube: ["aaaaaaaaaaa"],
    youtubeMembers: ["bbbbbbbbbbb"],
    bilibili: "BV1xx411c7mD",
  } as Upload
  assert.deepEqual(uploadVideoRefs(upload), [
    { platform: "youtube", id: "aaaaaaaaaaa" },
    { platform: "youtube", id: "bbbbbbbbbbb", members: true },
    { platform: "niconico", id: "sm9" },
    { platform: "bilibili", id: "BV1xx411c7mD" },
  ])
  // A packaged cover rides on the niconico video only.
  assert.deepEqual(uploadVideoRefs(upload, new Map([["sm9", COVER]]))[2], {
    platform: "niconico",
    id: "sm9",
    cover: COVER,
  })
})

test("a niconico cover must be a Bilibili cover file of a listed upload", () => {
  const uploaded = [{ niconico: "sm9" }, { niconico: null }] as Upload[]
  assert.deepEqual(
    nicoCoversOf(
      [{ niconico: "sm9", cover_url: COVER, source: "BV1x" }],
      uploaded,
    ),
    new Map([["sm9", COVER]]),
  )
  assert.throws(
    () => nicoCoversOf([{ niconico: "sm10", cover_url: COVER }], uploaded),
    /names no upload: sm10/u,
  )
  assert.throws(
    () =>
      nicoCoversOf(
        [
          { niconico: "sm9", cover_url: COVER },
          { niconico: "sm9", cover_url: COVER },
        ],
        uploaded,
      ),
    /repeated: sm9/u,
  )
  for (const bad of [
    COVER.replace("https:", "http:"),
    COVER.replace("i0.hdslb.com", "i0.hdslb.com.example.com"),
    COVER.replace("i0.", "s1."),
    COVER.replace("/bfs/archive/", "/bfs/face/"),
    `${COVER}?token=1`,
    COVER.replace(".jpg", ".gif"),
  ])
    assert.throws(
      () => nicoCoversOf([{ niconico: "sm9", cover_url: bad }], uploaded),
      /not a Bilibili cover file: sm9/u,
      bad,
    )
})
