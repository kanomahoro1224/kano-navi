import assert from "node:assert/strict"
import test from "node:test"
import type { Post, PostArchiveItem, PostRepost } from "../src/types.ts"
import {
  groupBlocksByDay,
  shownPost,
  stripLeadingMentions,
  timelineBlocks,
} from "../src/posts/blocks.ts"

const own = (
  id: string,
  publishedAt: string,
  extra: Partial<Post> = {},
): Post =>
  ({
    id,
    source: "x",
    accountHandle: "kano_example",
    publishedAt,
    text: id,
    kind: "post",
    replyToStatusId: null,
    ...extra,
  }) as Post

const repost = (
  account: string,
  statusId: string,
  repostedAt: string,
): PostRepost => ({
  kind: "repost",
  id: `repost-${account}-${statusId}`,
  accountHandle: account,
  accountUrl: `https://x.example.invalid/${account}`,
  repostedAt,
  status: {
    id: statusId,
    authorHandle: "artist_example",
    authorName: "Artist",
    authorAvatarUrl: null,
    text: "Reposted",
    publishedAt: "2024-01-01T00:00:00Z",
    url: `https://x.example.invalid/artist_example/status/${statusId}`,
    unavailable: false,
    media: [],
    quote: null,
  },
})

const shape = (items: PostArchiveItem[]) =>
  timelineBlocks(items).map((block) =>
    block.type === "posts"
      ? `${block.key}:${block.posts.map((post) => post.id).join(">")}`
      : `${block.key}:${block.reposts.map((item) => item.id).join(",")}`,
  )

test("consecutive own posts answering the one before merge into a thread, oldest first", () => {
  const items = [
    own("4", "2026-10-02T03:00:00Z"),
    own("3", "2026-10-01T03:20:00Z", { replyToStatusId: "2" }),
    own("2", "2026-10-01T03:10:00Z", { replyToStatusId: "1" }),
    own("1", "2026-10-01T03:00:00Z"),
    own("0", "2026-09-30T03:00:00Z"),
  ]
  // The block keeps its newest post's key, so an older page adding the
  // thread's start keeps it in place.
  assert.deepEqual(shape(items), ["4:4", "3:1>2>3", "0:0"])
})

test("a thread needs each post to answer the one right before it, from the same account", () => {
  assert.deepEqual(
    shape([
      // Answers a post that is not the next one down.
      own("3", "2026-10-01T03:20:00Z", { replyToStatusId: "1" }),
      own("2", "2026-10-01T03:10:00Z"),
      own("1", "2026-10-01T03:00:00Z"),
    ]),
    ["3:3", "2:2", "1:1"],
  )
  assert.deepEqual(
    shape([
      own("2", "2026-10-01T03:10:00Z", {
        replyToStatusId: "1",
        accountHandle: "unit_example",
      }),
      own("1", "2026-10-01T03:00:00Z"),
    ]),
    ["2:2", "1:1"],
  )
  assert.deepEqual(
    shape([
      own("2", "2026-10-01T03:10:00Z", { replyToStatusId: "1" }),
      repost("kano_example", "90", "2026-10-01T03:05:00Z"),
      own("1", "2026-10-01T03:00:00Z"),
    ]),
    ["2:2", "repost-kano_example-90:repost-kano_example-90", "1:1"],
  )
})

test("a thread split across pages joins once the older page loads", () => {
  const first = [own("2", "2026-10-01T03:10:00Z", { replyToStatusId: "1" })]
  assert.deepEqual(shape(first), ["2:2"])
  assert.deepEqual(shape([...first, own("1", "2026-10-01T03:00:00Z")]), [
    "2:1>2",
  ])
})

test("a thread that runs past midnight stays under the Japan day it began", () => {
  const months = groupBlocksByDay([
    // 00:10 on 2 October in Japan.
    own("2", "2026-10-01T15:10:00Z", { replyToStatusId: "1" }),
    // 23:50 on 1 October in Japan.
    own("1", "2026-10-01T14:50:00Z"),
  ])
  assert.deepEqual(
    months.map((month) => ({
      month: month.month,
      days: month.days.map((day) => [day.day, day.blocks.length]),
    })),
    [{ month: "2026-10", days: [["2026-10-01", 1]] }],
  )
})

test("an account's reposts in a row on one day merge, dated by the repost", () => {
  const items: PostArchiveItem[] = [
    repost("kano_example", "93", "2026-10-02T12:00:00Z"),
    repost("kano_example", "92", "2026-10-02T11:00:00Z"),
    repost("kano_example", "91", "2026-10-02T10:00:00Z"),
    repost("unit_example", "90", "2026-10-02T09:00:00Z"),
    repost("Unit_Example", "89", "2026-10-02T08:00:00Z"),
    // The next Japan day starts another group.
    repost("Unit_Example", "88", "2026-10-01T08:00:00Z"),
    own("1", "2026-10-01T03:00:00Z"),
    repost("kano_example", "87", "2026-10-01T02:00:00Z"),
  ]
  assert.deepEqual(shape(items), [
    "repost-kano_example-93:repost-kano_example-93,repost-kano_example-92,repost-kano_example-91",
    "repost-unit_example-90:repost-unit_example-90,repost-Unit_Example-89",
    "repost-Unit_Example-88:repost-Unit_Example-88",
    "1:1",
    "repost-kano_example-87:repost-kano_example-87",
  ])
  const months = groupBlocksByDay(items)
  assert.deepEqual(
    months[0].days.map((day) => [day.day, day.blocks.length]),
    [
      ["2026-10-02", 2],
      ["2026-10-01", 3],
    ],
  )
})

test("a reply drops only the @mentions its wording opens with", () => {
  assert.equal(stripLeadingMentions("@a_1 @b2 thanks @c3!"), "thanks @c3!")
  assert.equal(stripLeadingMentions("@a_1\nline"), "line")
  assert.equal(stripLeadingMentions("@a_1"), "")
  assert.equal(stripLeadingMentions("email@a_1 hi"), "email@a_1 hi")
  assert.equal(stripLeadingMentions("@a_1's post"), "@a_1's post")
  assert.equal(stripLeadingMentions("hi @a_1"), "hi @a_1")
})

test("a reply's wording and translations lose their leading mentions; a post keeps its own", () => {
  const reply = own("1", "2026-10-01T03:00:00Z", {
    kind: "reply",
    replyToStatusId: "900",
    text: "@other_example ありがとう @friend_example",
    translations: {
      en: {
        text: "@other_example Thank you @friend_example",
        origin: "machine",
      },
    },
  })
  const shown = shownPost(reply)
  assert.equal(shown.text, "ありがとう @friend_example")
  assert.equal(shown.translations?.en?.text, "Thank you @friend_example")
  assert.equal(reply.text, "@other_example ありがとう @friend_example")

  const post = own("2", "2026-10-01T03:00:00Z", { text: "@other_example hi" })
  assert.equal(shownPost(post), post)
})

test("a thread post drops only its own account's leading mentions", () => {
  assert.equal(
    stripLeadingMentions(
      "@Kano_Example @kano_example @friend_example hi",
      "kano_example",
    ),
    "@friend_example hi",
  )
  const thread = own("3", "2026-10-01T03:00:00Z", {
    replyToStatusId: "2",
    text: "@kano_example @friend_example thanks for coming",
    translations: {
      en: { text: "@kano_example @friend_example Thanks", origin: "machine" },
    },
  })
  const shown = shownPost(thread)
  assert.equal(shown.text, "@friend_example thanks for coming")
  assert.equal(shown.translations?.en?.text, "@friend_example Thanks")
  // A mention its author opened with stays whole.
  const opened = own("4", "2026-10-01T03:00:00Z", {
    replyToStatusId: "3",
    text: "@friend_example see you",
  })
  assert.equal(shownPost(opened), opened)
})
