import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement } from "react"
import { createServer } from "vite"
import { browser, render, type Rendered } from "./dom.ts"
import type { Post } from "../src/types.ts"
import { birthdayTimeline, isBirthday } from "../src/dashboard/birthday.ts"
import { standsAlone } from "../src/dashboard/week-days.ts"
import { tokyoDay } from "../src/lib/tokyo-time.ts"

const post = (id: string, publishedAt: string, more: Partial<Post> = {}) =>
  ({
    id,
    source: "x",
    accountHandle: "synthetic",
    accountUrl: null,
    publishedAt,
    text: "お誕生日おめでとう",
    url: `https://social.example.test/status/${id}`,
    media: [],
    mediaUrl: null,
    mediaStatus: "none",
    ...more,
  }) as Post

test("the birthday is December 24 of any year, and keeps its own row in the week", () => {
  assert.equal(isBirthday("2026-12-24"), true)
  assert.equal(isBirthday("2031-12-24"), true)
  assert.equal(isBirthday("2026-12-23"), false)
  assert.equal(isBirthday(""), false)
  assert.equal(standsAlone("2026-12-24", "2026-12-22"), true)
  assert.equal(standsAlone("2026-12-22", "2026-12-22"), true)
  assert.equal(standsAlone("2026-12-25", "2026-12-22"), false)
})

test("the timeline holds one post for every past birthday, on its own day", () => {
  const [today, ...past] = birthdayTimeline("2026-12-24", [])
  assert.deepEqual(today, { year: 2026, words: null })
  assert.deepEqual(
    past.map(({ year }) => year),
    Array.from({ length: 13 }, (_, index) => 2025 - index),
  )
  for (const { year, words } of past) {
    assert.equal(tokyoDay(words!.publishedAt), `${year}-12-24`)
    assert.match(words!.url, /\/status\/\d+$/u)
  }
})

test("the day's own words are Kano's first post naming her birthday in Japan's day", () => {
  const wordsOf = (posts: Post[]) =>
    birthdayTimeline("2026-12-24", posts)[0].words?.url ?? null
  const first = post("first", "2026-12-23T15:00:00Z")
  const later = post("later", "2026-12-24T03:00:00Z")
  assert.equal(wordsOf([later, first]), first.url)
  // The eve in Japan, another account's wishes, a post X lost and a post
  // about something else leave the year waiting.
  assert.equal(
    wordsOf([
      post("eve", "2026-12-23T14:59:59Z"),
      post("fan", "2026-12-24T01:00:00Z", { promoted: true }),
      post("gone", "2026-12-24T01:00:00Z", { deletedOnX: true }),
      post("other", "2026-12-24T01:00:00Z", { text: "配信はじめるよ" }),
    ]),
    null,
  )
})

test("the sleigh runs once per page load, then stays parked", async () => {
  const vite = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  const previousAct = (globalThis as any).IS_REACT_ACT_ENVIRONMENT
  ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true
  let root: Rendered | undefined
  try {
    const { BirthdayLead } = await vite.ssrLoadModule(
      "/src/dashboard/components/birthday.tsx",
    )
    const mount = () =>
      act(async () => {
        root = render(createElement(BirthdayLead, { t: (key: string) => key }))
      })
    const running = () =>
      root!.container
        .querySelector(".birthday-lead")!
        .classList.contains("is-running")
    const ended = (selector: string) =>
      act(async () => {
        root!.container.querySelector(selector)!.dispatchEvent(
          new browser.Event("animationend", {
            bubbles: true,
          }) as unknown as Event,
        )
      })
    await mount()
    assert.equal(running(), true)
    // A part's own animation ending inside the sleigh does not stop the run.
    await ended(".sleigh-deer")
    assert.equal(running(), true)
    await ended(".birthday-sleigh")
    assert.equal(running(), false)

    await act(async () => root!.unmount())
    await mount()
    assert.equal(running(), false)
  } finally {
    await act(async () => root?.unmount())
    ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = previousAct
    await vite.close()
  }
})
