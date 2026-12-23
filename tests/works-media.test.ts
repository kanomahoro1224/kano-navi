import assert from "node:assert/strict"
import test from "node:test"

import { mediaSrcSet } from "../src/lib/media.ts"
import { uploadLinks } from "../src/works/content.ts"
import type { Upload } from "../src/works/types.ts"

test("an upload links each platform it was posted to", () => {
  const upload = {
    niconico: "sm10000001",
    youtube: ["aaaaaaaaaaa"],
    youtubeMembers: ["ddddddddddd"],
    bilibili: "BV1aaaaaaaaa",
  } as Upload
  assert.deepEqual(uploadLinks(upload), [
    {
      platform: "niconico",
      id: "sm10000001",
      href: "https://www.nicovideo.jp/watch/sm10000001",
    },
    {
      platform: "youtube",
      id: "aaaaaaaaaaa",
      href: "https://www.youtube.com/watch?v=aaaaaaaaaaa",
    },
    {
      platform: "youtube",
      id: "ddddddddddd",
      href: "https://www.youtube.com/watch?v=ddddddddddd",
      members: true,
    },
    {
      platform: "bilibili",
      id: "BV1aaaaaaaaa",
      href: "https://www.bilibili.com/video/BV1aaaaaaaaa",
    },
  ])
  assert.deepEqual(
    uploadLinks({
      niconico: null,
      youtube: [],
      youtubeMembers: [],
      bilibili: null,
    } as unknown as Upload),
    [],
  )
})

test("works covers list the server's smaller copies", () => {
  const cover = "/media/works/0123456789ab.png"
  assert.equal(
    mediaSrcSet(cover, 700),
    [`${cover}?w=320 320w`, `${cover}?w=640 640w`, `${cover} 700w`].join(", "),
  )
  assert.equal(mediaSrcSet("/media/works/0123456789ab.gif", 700), undefined)
  assert.equal(mediaSrcSet("/media/works/../x.png", 700), undefined)
})
