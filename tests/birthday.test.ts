import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement, type ReactNode } from "react"
import { createServer } from "vite"
import { browser, click, render, type Rendered } from "./dom.ts"
import type { Post } from "../src/types.ts"
import {
  birthdayScene,
  birthdayTimeline,
  dayLeft,
  readyPostUrl,
  sleighPostUrl,
} from "../src/dashboard/birthday.ts"
import { standsAlone } from "../src/dashboard/week-days.ts"
import { isBirthday } from "../src/lib/birthday.ts"
import { tokyoDay } from "../src/lib/tokyo-time.ts"

// The archive's timeline reads this as a global, which the test window does
// not set.
Object.defineProperty(globalThis, "getComputedStyle", {
  configurable: true,
  value: browser.getComputedStyle.bind(browser),
})

const vite = await createServer({
  configFile: false,
  envDir: false,
  server: { middlewareMode: true, watch: null, ws: false },
  optimizeDeps: { noDiscovery: true, include: [] },
  resolve: { alias: { "@": path.resolve("src") } },
})
const { BirthdayLead, BirthdayYears } = await vite.ssrLoadModule(
  "/src/dashboard/components/birthday.tsx",
)
const { BirthdayCake, useBalloons } = await vite.ssrLoadModule(
  "/src/dashboard/components/birthday-balloons.tsx",
)
const { AppSettingsProvider } = await vite.ssrLoadModule(
  "/src/app-settings.tsx",
)
const { ProfilePortrait } = await vite.ssrLoadModule(
  "/src/dashboard/components/profile-portrait.tsx",
)
const { SiteHeader } = await vite.ssrLoadModule("/src/site/site-shell.tsx")
const { PostTimeline } = await vite.ssrLoadModule(
  "/src/posts/post-timeline.tsx",
)
await vite.close()
;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true

const t = (key: string) => key

async function mount(element: ReactNode) {
  let root!: Rendered
  await act(async () => {
    root = render(element)
  })
  return root
}

/** Ends an animation on an element, as the browser reports it. */
const ended = (element: Element) =>
  act(async () => {
    element.dispatchEvent(
      new browser.Event("animationend", { bubbles: true }) as unknown as Event,
    )
  })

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

test("the day's picture is the first photo a post naming her birthday holds", () => {
  const photo = (url: string, more = {}) => ({
    id: null,
    url,
    status: "ready",
    sourceUrl: null,
    width: 900,
    ...more,
  })
  const pictureOf = (posts: Post[]) =>
    birthdayTimeline("2026-12-24", posts)[0].words?.picture
  const words = post("words", "2026-12-23T15:00:00Z")
  const later = post("later", "2026-12-24T03:00:00Z", {
    media: [photo("/media/later")],
  })
  assert.equal(pictureOf([words]), undefined)
  // The words' own photo needs no link of its own; another post's opens it.
  assert.deepEqual(
    pictureOf([{ ...words, media: [photo("/media/words")] }, later]),
    { src: "/media/words", width: 900, href: undefined },
  )
  assert.deepEqual(pictureOf([words, later]), {
    src: "/media/later",
    width: 900,
    href: later.url,
  })
  // A video's still and a photo not fetched yet are no pictures.
  const media = [
    photo("/media/still", { kind: "video" }),
    photo("/media/pending", { status: "pending" }),
  ]
  assert.equal(pictureOf([{ ...words, media }]), undefined)
})

test("a year shows its picture, and its words alone where the image is missing", async () => {
  const root = await mount(
    createElement(
      AppSettingsProvider,
      null,
      createElement(BirthdayYears, {
        day: "2026-12-24",
        posts: [],
        locale: "ja",
        t,
      }),
    ),
  )
  const years = [...root.container.querySelectorAll(".birthday-year")]
  const [waiting, own] = years
  assert.equal(waiting.querySelector("img"), null)
  assert.ok(waiting.querySelector(".birthday-year-picture"))
  // A picture from another post is a link to it.
  const { picture } = birthdayTimeline("2026-12-24", [])[1].words!
  assert.equal(
    own.querySelector("a.birthday-year-picture")?.getAttribute("href"),
    picture!.href,
  )
  const image = own.querySelector("img")!
  assert.match(image.getAttribute("src")!, /^\/media\/[a-f0-9]{64}$/u)
  assert.match(image.getAttribute("srcset")!, /w=320 320w/u)
  await act(async () => {
    image.dispatchEvent(new browser.Event("error") as unknown as Event)
  })
  assert.equal(own.querySelector(".birthday-year-picture"), null)
  assert.ok(own.querySelector(".birthday-year-words"))
  await act(async () => root.unmount())
})

test("the birthday has an evening before it and a day after it, in Japan", () => {
  const scenes = [
    "2026-12-23T17:59:59",
    "2026-12-23T18:00:00",
    "2026-12-23T23:59:59",
    "2026-12-24T00:00:00",
    "2026-12-24T23:59:59",
    "2026-12-25T00:00:00",
    "2026-12-25T23:59:59",
    "2026-12-26T00:00:00",
  ].map((time) => birthdayScene(`${time}+09:00`))
  assert.deepEqual(scenes, [
    null,
    "eve",
    "eve",
    "day",
    "day",
    "after",
    "after",
    null,
  ])
})

test("a page left open sees the deer wait, set off at midnight and sleep it off", async () => {
  const lead = (scene: string) =>
    createElement(BirthdayLead, { scene, now: Date.now(), t })
  const root = await mount(lead("eve"))
  const section = root.container.querySelector(".birthday-lead")!
  const seen = () => ({
    running: section.classList.contains("is-running"),
    line: section.querySelector("h2")!.textContent,
    post: section.querySelector("a")!.getAttribute("href"),
    candle: Boolean(section.querySelector(".sleigh-candle")),
  })
  assert.deepEqual(seen(), {
    running: false,
    line: "birthday.eve",
    post: readyPostUrl,
    candle: true,
  })
  // The candle is lit at midnight, not before.
  assert.equal(section.querySelector(".sleigh-flame"), null)

  await act(async () => root.update(lead("day")))
  assert.deepEqual(seen(), {
    running: true,
    line: "birthday.greeting",
    post: sleighPostUrl,
    candle: true,
  })
  // It leaves from where it waited, not from beyond the page's edge.
  assert.ok(section.classList.contains("has-waited"))

  await act(async () => root.update(lead("after")))
  assert.deepEqual(seen(), {
    running: false,
    line: "birthday.after",
    post: sleighPostUrl,
    candle: false,
  })
  await act(async () => root.unmount())
})

test("the sleigh runs once per page load, then stays parked", async () => {
  const lead = () =>
    createElement(BirthdayLead, { scene: "day", now: Date.now(), t })
  let root = await mount(lead())
  const running = () =>
    root.container
      .querySelector(".birthday-lead")!
      .classList.contains("is-running")
  assert.equal(running(), true)
  // A part's own animation ending inside the sleigh does not stop the run.
  await ended(root.container.querySelector(".sleigh-deer")!)
  assert.equal(running(), true)
  await ended(root.container.querySelector(".birthday-sleigh")!)
  assert.equal(running(), false)

  await act(async () => root.unmount())
  root = await mount(lead())
  assert.equal(running(), false)
  await act(async () => root.unmount())
})

test("the candle burns down with Japan's day and is out in its last minute", async () => {
  assert.equal(dayLeft("2026-12-24T00:00:00+09:00"), 1)
  assert.equal(dayLeft("2026-12-24T18:00:00+09:00"), 0.25)

  const candleAt = async (time: string) => {
    const now = Date.parse(`2026-12-24T${time}+09:00`)
    const root = await mount(
      createElement(BirthdayLead, { scene: "day", now, t }),
    )
    const candle = root.container.querySelector(".sleigh-candle")!
    const seen = {
      height: Number(candle.querySelector("svg")!.getAttribute("height")),
      lit: Boolean(candle.querySelector(".sleigh-flame")),
    }
    await act(async () => root.unmount())
    return seen
  }
  const [midnight, noon, late, last] = [
    await candleAt("00:00:00"),
    await candleAt("12:00:00"),
    await candleAt("23:58:59"),
    await candleAt("23:59:00"),
  ]
  assert.ok(midnight.height > noon.height && noon.height > late.height)
  assert.ok(last.height > 0)
  assert.deepEqual(
    [midnight, noon, late, last].map(({ lit }) => lit),
    [true, true, true, false],
  )
})

function Card({ birthday = false }: { birthday?: boolean }) {
  const { release, sky } = useBalloons(birthday)
  return createElement(
    "div",
    null,
    createElement(ProfilePortrait, { avatarUrl: null, release, t }),
    createElement(BirthdayCake, { release, t }),
    sky,
  )
}

test("her portrait and the cake let balloons up, and each leaves as it passes", async () => {
  const root = await mount(createElement(Card))
  const balloons = () => [...root.container.querySelectorAll(".balloon")]
  assert.equal(balloons().length, 0)
  // Dressed for the day, the button is still named by what it does.
  const portrait = root.container.querySelector("button.profile-portrait")!
  assert.equal(portrait.getAttribute("aria-label"), "birthday.balloons")
  assert.ok(portrait.querySelector('.birthday-wear[aria-hidden="true"]'))
  await click(root.container.querySelector(".profile-portrait"))
  const bunch = balloons().length
  assert.ok(bunch > 0)
  await click(root.container.querySelector(".birthday-cake"))
  assert.equal(balloons().length, bunch * 2)

  // The sway inside a balloon ends no flight; its own rise does.
  await ended(balloons()[0].querySelector("svg")!)
  assert.equal(balloons().length, bunch * 2)
  await ended(balloons()[0])
  assert.equal(balloons().length, bunch * 2 - 1)

  // Tapping on and on fills the card only so far.
  for (let tap = 0; tap < 10; tap += 1)
    await click(root.container.querySelector(".profile-portrait"))
  assert.ok(balloons().length <= bunch * 4)
  while (balloons().length) await ended(balloons()[0])
  assert.equal(root.container.querySelector(".balloons"), null)
  await act(async () => root.unmount())
})

test("on the day balloons go up by themselves, for a page in sight", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] })
  const pass = (ms: number) => act(async () => context.mock.timers.tick(ms))
  let hidden = false
  context.mock.getter(browser.document, "hidden", () => hidden)
  const root = await mount(createElement(Card, { birthday: true }))
  const balloons = () => [...root.container.querySelectorAll(".balloon")]
  const land = async () => {
    while (balloons().length) await ended(balloons()[0])
  }
  assert.equal(balloons().length, 0)
  await pass(5_000)
  const bunch = balloons().length
  assert.ok(bunch > 0)

  // The next flight adds none to those still up, and the one after flies.
  await pass(45_000)
  assert.equal(balloons().length, bunch)
  await land()
  await pass(45_000)
  assert.equal(balloons().length, bunch)
  await land()

  // Out of sight none starts; the one that came due waits to be seen.
  hidden = true
  await pass(120_000)
  assert.equal(balloons().length, 0)
  hidden = false
  await act(async () => {
    browser.document.dispatchEvent(new browser.Event("visibilitychange"))
  })
  assert.equal(balloons().length, bunch)
  await land()

  // The day over, nothing goes up any more.
  await act(async () => root.update(createElement(Card)))
  await pass(120_000)
  assert.equal(balloons().length, 0)
  await act(async () => root.unmount())
})

test("on any other day her portrait is no button and wears no crown", async () => {
  const root = await mount(
    createElement(ProfilePortrait, { avatarUrl: null, release: null, t }),
  )
  assert.ok(root.container.querySelector("span.profile-portrait"))
  assert.equal(root.container.querySelector("button"), null)
  assert.equal(root.container.querySelector(".birthday-wear"), null)
  await act(async () => root.unmount())
})

test("the other pages' header portrait wears the crown through Japan's day", async (context) => {
  // 23:59:30 on December 23 in Japan.
  context.mock.timers.enable({
    apis: ["Date", "setTimeout"],
    now: Date.parse("2026-12-23T14:59:30Z"),
  })
  // The header's clock asks the window for its timers.
  for (const name of ["setTimeout", "clearTimeout"] as const)
    context.mock.method(browser, name, globalThis[name])
  const header = (page: string) =>
    createElement(
      AppSettingsProvider,
      null,
      createElement(SiteHeader, { page }),
    )
  const crowned = (root: Rendered) =>
    Boolean(root.container.querySelector(".site-brand .site-brand-crown"))
  const pass = (ms: number) =>
    act(async () => {
      context.mock.timers.tick(ms)
    })
  const works = await mount(header("works"))
  const board = await mount(header("board"))
  // The clock never stops by itself, so a failure must stop it too.
  context.after(() =>
    act(async () => {
      works.unmount()
      board.unmount()
    }),
  )
  assert.equal(crowned(works), false)
  await pass(31_000)
  assert.equal(crowned(works), true)
  // The board's profile card wears its own.
  assert.equal(crowned(board), false)

  context.mock.timers.setTime(Date.parse("2026-12-24T14:59:30Z"))
  await pass(0)
  assert.equal(crowned(works), true)
  await pass(31_000)
  assert.equal(crowned(works), false)
})

test("the archive marks every December 24, by Japan's day", async () => {
  const root = await mount(
    createElement(
      AppSettingsProvider,
      null,
      createElement(PostTimeline, {
        archive: {
          items: [
            // 00:30 on December 25 in Japan, still the 24th in UTC.
            post("after", "2024-12-24T15:30:00Z"),
            post("day", "2024-12-24T12:00:00Z"),
            post("eve", "2024-12-23T12:00:00Z"),
            post("earlier", "2016-12-23T15:10:00Z"),
          ],
        },
        isLoading: false,
        error: null,
        moreFailed: false,
        onRetry() {},
        onLoadMore() {},
        onNewer() {},
        monthCounts: null,
        jump: null,
        onVisibleMonth() {},
        emptyTitle: "",
        avatarUrl: null,
        locale: "en",
        now: Date.parse("2026-12-20T00:00:00Z"),
        t,
        onOpenMedia() {},
      }),
    ),
  )
  const days = [...root.container.querySelectorAll<HTMLElement>(".posts-day")]
  assert.deepEqual(
    days.map((day) => [
      day.dataset.day,
      Boolean(day.querySelector(".posts-day-date .birthday-mark")),
      day.getAttribute("aria-label")!.includes("birthday.day"),
    ]),
    [
      ["2024-12-25", false, false],
      ["2024-12-24", true, true],
      ["2024-12-23", false, false],
      ["2016-12-24", true, true],
    ],
  )
  await act(async () => root.unmount())
})

test("with less motion the balloons hang until asked away", async (context) => {
  context.mock.method(browser, "matchMedia", () => ({ matches: true }))
  context.mock.timers.enable({ apis: ["setTimeout"] })
  const root = await mount(createElement(Card, { birthday: true }))
  const portrait = root.container.querySelector(".profile-portrait")
  // None goes up unasked.
  await act(async () => context.mock.timers.tick(120_000))
  assert.equal(root.container.querySelector(".balloon"), null)
  await click(portrait)
  assert.ok(root.container.querySelector(".balloon"))
  await click(portrait)
  assert.equal(root.container.querySelector(".balloon"), null)
  await act(async () => root.unmount())
})
