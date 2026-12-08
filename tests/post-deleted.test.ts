import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement } from "react"
import { createServer } from "vite"
import { dashboardMessages } from "../src/dashboard/dashboard-i18n.ts"
import { browser, click, render, type Rendered } from "./dom.ts"

/** Loads modules through Vite, so the `@/` imports of the views resolve. */
async function withVite(run: (load: (id: string) => Promise<any>) => unknown) {
  const vite = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  try {
    await run((id) => vite.ssrLoadModule(id))
  } finally {
    await vite.close()
  }
}

test("a post deleted on X is marked and its video still opens the viewer", async () => {
  await withVite(async (load) => {
    const [
      { PostWall },
      { AppSettingsProvider, PageMessagesProvider, useAppSettings },
    ] = await Promise.all([
      load("/src/dashboard/components/post-wall.tsx"),
      load("/src/app-settings.tsx"),
    ])
    const post = (id: string, deletedOnX?: boolean) => ({
      id,
      source: "x",
      accountHandle: "example",
      url: `https://x.example.invalid/example/status/${id}`,
      text: "clip",
      publishedAt: "2026-10-08T12:00:00+09:00",
      mediaUrl: null,
      mediaStatus: "ready",
      media: [
        {
          id: `x-${id}`,
          url: `/media/x-${id}?v=synthetic`,
          status: "ready",
          sourceUrl: null,
          kind: "video",
        },
      ],
      translations: {},
      sourceLanguage: "ja",
      ...(deletedOnX === undefined ? {} : { deletedOnX }),
    })
    const gone = post("1900000000000000910", true)
    const live = post("1900000000000000911")
    const opened: { items: any[]; index: number }[] = []
    function Harness() {
      const { locale, t } = useAppSettings()
      return createElement(PostWall, {
        posts: [gone, live],
        latestPost: gone,
        accounts: ["example"],
        bilibiliAccounts: [],
        avatarUrl: null,
        windowDays: 14,
        isLoading: false,
        locale,
        now: Date.parse("2026-10-08T21:00:00+09:00"),
        t,
        onOpenMedia: (items: any[], index: number) =>
          opened.push({ items, index }),
        archiveHref: () => "/posts",
      })
    }
    const globals = globalThis as any
    const previous = {
      act: globals.IS_REACT_ACT_ENVIRONMENT,
      ResizeObserver: globals.ResizeObserver,
      getComputedStyle: globals.getComputedStyle,
    }
    globals.IS_REACT_ACT_ENVIRONMENT = true
    globals.ResizeObserver = class {
      observe() {}
      disconnect() {}
    }
    globals.getComputedStyle = (element: Element) =>
      browser.getComputedStyle(element as any)
    let root: Rendered | undefined
    try {
      await act(async () => {
        root = render(
          createElement(
            AppSettingsProvider,
            null,
            createElement(
              PageMessagesProvider,
              { messages: dashboardMessages },
              createElement(Harness),
            ),
          ),
        )
      })
      const notes = [
        ...root!.container.querySelectorAll("article.post-note"),
      ] as Element[]
      const byLink = (note: Element) =>
        note.querySelector(".post-note-open")?.getAttribute("href") ?? null
      const goneNote = notes.find((note) => !byLink(note))!
      const liveNote = notes.find((note) => byLink(note) === live.url)!
      assert.ok(goneNote && liveNote)
      // The deleted post holds a quiet mark where its X link would be and
      // links nowhere on X.
      const mark = goneNote.querySelector(".post-note-deleted")!
      assert.equal(mark.tagName, "SPAN")
      assert.equal(mark.textContent, "Deleted")
      assert.equal(mark.getAttribute("title"), "Deleted from X")
      assert.equal(goneNote.querySelector(`a[href="${gone.url}"]`), null)
      // Its video still opens the viewer, keeping its mark, without a link.
      const still = goneNote.querySelector(".post-note-media .media-opener")!
      assert.equal(still.tagName, "BUTTON")
      assert.ok(still.querySelector(".media-kind-mark.is-video"))
      await click(still)
      assert.deepEqual(
        opened.at(-1)!.items.map((entry) => [entry.kind, entry.href ?? null]),
        [["video", null]],
      )
      // A post X still has keeps its link and plays on X.
      assert.equal(liveNote.querySelector(".post-note-deleted"), null)
      assert.equal(
        liveNote
          .querySelector(".post-note-media .media-opener")!
          .getAttribute("href"),
        live.url,
      )
      for (const locale of ["en", "ja", "zh-CN"] as const)
        for (const key of ["feed.deleted", "feed.deletedOnX"] as const)
          assert.ok(dashboardMessages[locale][key], `${locale} ${key}`)
    } finally {
      if (root) await act(async () => root!.unmount())
      globals.IS_REACT_ACT_ENVIRONMENT = previous.act
      globals.ResizeObserver = previous.ResizeObserver
      globals.getComputedStyle = previous.getComputedStyle
    }
  })
})
