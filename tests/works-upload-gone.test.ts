import assert from "node:assert/strict"
import test from "node:test"

import { markGone } from "../scripts/works-upload-gone.ts"
import { uploadLinks } from "../src/works/content.ts"
import type { Upload } from "../src/works/types.ts"
import {
  linkDeleted,
  linkHref,
  listedUploads,
  uploadDeleted,
} from "../src/works/upload-gone.ts"
import type {
  WorksUploadsOverlay,
  WorksUploadState,
} from "../src/works/use-works-uploads.ts"

const archive =
  "https://web.archive.org/web/20100301000000/http://www.nicovideo.jp/watch/sm9"

function upload(videos: Partial<Upload> = {}) {
  return {
    song: "synthetic song",
    niconico: "sm9",
    youtube: [],
    youtubeMembers: ["aaaaaaaaaaa"],
    bilibili: null,
    ...videos,
  } as unknown as Upload
}

test("a deleted upload names its gone platforms in order and its niconico archive", () => {
  const item = upload({ youtube: ["bbbbbbbbbbb"], bilibili: "BV1xx411c7mD" })
  markGone(item, { gone: " bilibili;niconico ", archive })
  assert.deepEqual(item.gone, ["niconico", "bilibili"])
  assert.deepEqual(item.archives, { niconico: archive })

  const untouched = upload()
  markGone(untouched, { gone: "", archive: "" })
  markGone(untouched, {})
  assert.equal("gone" in untouched, false)
  assert.equal("archives" in untouched, false)

  // Members-only videos count as the upload's YouTube videos.
  const members = upload()
  markGone(members, { gone: "youtube" })
  assert.deepEqual(members.gone, ["youtube"])
})

test("a gone list names only known platforms the upload is on, once each", () => {
  for (const gone of ["vimeo", "bilibili", "niconico;niconico"])
    assert.throws(() => markGone(upload(), { gone }))
  assert.throws(() =>
    markGone(upload({ youtubeMembers: [] }), { gone: "youtube" }),
  )
})

test("an archive is a Wayback copy of the upload's own deleted niconico page", () => {
  for (const bad of [
    "http://web.archive.org/web/20100301000000/http://www.nicovideo.jp/watch/sm9",
    "https://archive.invalid/web/20100301000000/http://www.nicovideo.jp/watch/sm9",
    "https://web.archive.org/web/201003010000/http://www.nicovideo.jp/watch/sm9",
    "https://web.archive.org/web/20100301000000/http://www.nicovideo.jp/watch/sm90",
    "https://web.archive.org/web/20100301000000/https://www.example.com/watch/sm9",
    "https://web.archive.org/web/20100301000000/http://www.nicovideo.jp/watch/sm9?x=1",
  ])
    assert.throws(
      () => markGone(upload(), { gone: "niconico", archive: bad }),
      bad,
    )
  // Only a deleted niconico video has an archive.
  assert.throws(() => markGone(upload(), { gone: "youtube", archive }))
  const plain = upload()
  markGone(plain, {
    gone: "niconico",
    archive:
      "https://web.archive.org/web/20100301000000/https://nicovideo.jp/watch/sm9",
  })
  assert.equal(plain.archives?.niconico?.endsWith("/watch/sm9"), true)
})

test("an upload is deleted when every video is gone in the collection or removed on its site", () => {
  const item = upload({ gone: ["niconico"], archives: { niconico: archive } })
  const [niconico, members] = uploadLinks(item)
  assert.equal(linkDeleted(item, niconico, undefined), true)
  assert.equal(linkDeleted(item, members, undefined), false)
  assert.equal(uploadDeleted(item, undefined), false)
  assert.equal(linkHref(item, niconico), archive)
  assert.equal(linkHref(item, members), members.href)

  const stored = (availability: string): WorksUploadState => ({
    cover: null,
    videos: [
      {
        source: "youtube",
        id: "aaaaaaaaaaa",
        title: "synthetic",
        url: members.href,
        publishedAt: null,
        scheduledAt: null,
        durationSeconds: null,
        availability,
      },
    ],
  })
  assert.equal(uploadDeleted(item, stored("removed")), true)
  // A private video can come back, so it is not deleted.
  assert.equal(uploadDeleted(item, stored("private")), false)

  // Without an archive a deleted niconico video keeps its own page.
  const bare = upload({ gone: ["niconico"], youtubeMembers: [] })
  assert.equal(uploadDeleted(bare, undefined), true)
  assert.equal(
    linkHref(bare, uploadLinks(bare)[0]),
    "https://www.nicovideo.jp/watch/sm9",
  )
  assert.equal(
    uploadDeleted(upload({ niconico: null, youtubeMembers: [] }), undefined),
    false,
  )
})

test("the list leaves out only wholly deleted uploads, unless turned on", () => {
  const gone = upload({ id: "gone", gone: ["niconico"], youtubeMembers: [] })
  const partly = upload({ id: "partly", gone: ["niconico"] })
  const removed = upload({ id: "removed", niconico: null })
  const hidden = upload({ id: "private", niconico: null })
  const all = [gone, partly, removed, hidden]
  const state = (availability: string) => ({
    cover: null,
    videos: [{ id: "aaaaaaaaaaa", availability }],
  })
  const overlay = (showDeleted?: boolean) =>
    ({
      updatedAt: "2026-06-30",
      revision: 1,
      uploads: { removed: state("removed"), private: state("private") },
      showDeleted,
    }) as unknown as WorksUploadsOverlay
  const ids = (value: WorksUploadsOverlay | undefined) =>
    listedUploads(all, value).map((item) => item.id)
  const every = ["gone", "partly", "removed", "private"]
  assert.deepEqual(ids(overlay(false)), ["partly", "private"])
  assert.deepEqual(ids(overlay(true)), every)
  // Unread, or from an older server without the field, the list leaves out
  // the uploads the collection lists as wholly gone.
  assert.deepEqual(ids(undefined), ["partly", "removed", "private"])
  assert.deepEqual(ids(overlay()), ["partly", "private"])
})

test("a TmBox track is gone with a Wayback copy of its own page, or links to the web archive", () => {
  const tmboxArchive =
    "https://web.archive.org/web/20130101000000/http://tmbox.net/pl/42"
  const item = upload({ niconico: null, youtubeMembers: [], tmbox: "42" })
  markGone(item, { gone: "tmbox", archive: tmboxArchive })
  assert.deepEqual(item.gone, ["tmbox"])
  assert.deepEqual(item.archives, { tmbox: tmboxArchive })
  const [link] = uploadLinks(item)
  assert.equal(link.platform, "tmbox")
  assert.equal(linkHref(item, link), tmboxArchive)
  assert.equal(uploadDeleted(item, undefined), true)

  // Without an archive the link asks the web archive for the closed page.
  const bare = upload({ youtubeMembers: [], tmbox: "42" })
  markGone(bare, { gone: "niconico;tmbox" })
  assert.deepEqual(bare.gone, ["niconico", "tmbox"])
  assert.deepEqual(
    uploadLinks(bare).map((entry) => linkHref(bare, entry)),
    [
      "https://www.nicovideo.jp/watch/sm9",
      "https://web.archive.org/web/2013/http://tmbox.net/pl/42",
    ],
  )

  assert.throws(() => markGone(upload(), { gone: "tmbox" }))
  for (const bad of [
    "https://web.archive.org/web/20130101000000/http://tmbox.net/pl/43",
    "https://web.archive.org/web/20130101000000/http://tmbox.net/user/42",
  ])
    assert.throws(
      () => markGone(upload({ tmbox: "42" }), { gone: "tmbox", archive: bad }),
      bad,
    )
  // A TmBox archive needs its track gone.
  assert.throws(() =>
    markGone(upload({ tmbox: "42" }), {
      gone: "niconico",
      archive: tmboxArchive,
    }),
  )
})
