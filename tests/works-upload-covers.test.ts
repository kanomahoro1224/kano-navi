import assert from "node:assert/strict"
import test from "node:test"

import { attachUploadCovers } from "../scripts/works-upload-covers.ts"
import type { Upload, WorksMedia } from "../src/works/types.ts"

const media: WorksMedia = {
  name: "0123456789ab.jpg",
  mimeType: "image/jpeg",
  byteSize: 10,
  sha256: "0123456789ab".padEnd(64, "0"),
  width: 1280,
  height: 720,
}

function uploads() {
  return [
    {
      niconico: "sm9",
      youtube: ["aaaaaaaaaaa"],
      youtubeMembers: [],
      bilibili: "BV1xx411c7mD",
    },
  ] as unknown as Upload[]
}

test("an upload takes the packaged cover of one of its own videos", async () => {
  const uploaded = uploads()
  const read: string[] = []
  await attachUploadCovers(
    [
      {
        video: "BV1xx411c7mD",
        file: "covers/a.jpg",
        source_page: "https://www.bilibili.com/video/BV1xx411c7mD",
        note: "not published",
      },
    ],
    uploaded,
    async (relative) => {
      read.push(relative)
      return media
    },
  )
  assert.deepEqual(read, ["投稿作品/covers/a.jpg"])
  assert.deepEqual(uploaded[0].cover, {
    media: media.name,
    width: 1280,
    height: 720,
    source: "https://www.bilibili.com/video/BV1xx411c7mD",
    thirdParty: false,
  })
})

test("an upload cover must name its upload, its folder and its video's page", async () => {
  const row = {
    video: "sm9",
    file: "covers/a.jpg",
    source_page: "https://www.nicovideo.jp/watch/sm9",
  }
  const read = async () => media
  const attach = (changes: Record<string, string>, uploaded = uploads()) =>
    attachUploadCovers([{ ...row, ...changes }], uploaded, read)
  await assert.rejects(attach({ video: "sm10" }), /names no upload: sm10/u)
  await assert.rejects(attach({ file: "../a.jpg" }), /outside covers/u)
  await assert.rejects(attach({ file: "covers/a.gif" }), /outside covers/u)
  for (const page of [
    "http://www.nicovideo.jp/watch/sm9",
    "https://example.com/watch/sm9",
    "https://www.nicovideo.jp/watch/sm8",
    "not a page",
  ])
    await assert.rejects(attach({ source_page: page }), /source/u, page)
  await assert.rejects(
    attachUploadCovers(
      [row, { ...row, file: "covers/b.jpg" }],
      uploads(),
      read,
    ),
    /two covers: sm9/u,
  )
})
