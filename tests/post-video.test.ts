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

test("a video or GIF with a cached file plays in the viewer instead of on X", async () => {
  await withVite(async (load) => {
    const [
      { PostWall, PostMediaView },
      { AppSettingsProvider, PageMessagesProvider, useAppSettings },
    ] = await Promise.all([
      load("/src/dashboard/components/post-wall.tsx"),
      load("/src/app-settings.tsx"),
    ])
    const item = (name: string, kind: string, video = false) => ({
      id: `x-${name}`,
      url: `/media/x-${name}?v=synthetic`,
      status: "ready",
      sourceUrl: null,
      kind,
      width: 640,
      height: 360,
      videoUrl: video ? `/media/x-${name}-file?v=synthetic` : null,
    })
    const post = {
      id: "1900000000000000910",
      source: "x",
      accountHandle: "example",
      url: "https://x.example.invalid/example/status/1900000000000000910",
      text: "clip",
      publishedAt: "2026-10-08T12:00:00+09:00",
      mediaUrl: null,
      mediaStatus: "ready",
      media: [item("clip", "video", true), item("later", "video")],
      translations: {},
      sourceLanguage: "ja",
      quote: {
        id: "1900000000000000911",
        authorHandle: "other",
        authorName: "Other",
        text: "quoted",
        publishedAt: "2026-10-07T12:00:00+09:00",
        url: "https://x.example.invalid/other/status/1900000000000000911",
        unavailable: false,
        media: [item("quoted", "gif", true)],
        translations: {},
        sourceLanguage: "ja",
      },
    }
    const opened: { items: any[]; index: number }[] = []
    function Harness() {
      const { locale, t } = useAppSettings()
      return createElement(
        "div",
        null,
        createElement(PostWall, {
          posts: [post],
          latestPost: post,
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
        }),
        createElement(
          "div",
          { className: "viewer" },
          createElement(PostMediaView, {
            item: item("clip", "video", true),
            t,
          }),
          createElement(PostMediaView, {
            item: item("quoted", "gif", true),
            t,
          }),
        ),
      )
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
      const note = root!.container.querySelector("article.post-note")!
      const grid = [...note.querySelector(".post-note-media")!.children]
      // The cached video opens the viewer; the one without a file still
      // plays on X. Both keep their mark.
      assert.deepEqual(
        grid.map((element) => [
          element.tagName,
          element.getAttribute("href"),
          element.querySelector(".media-kind-mark")?.className ?? null,
        ]),
        [
          ["BUTTON", null, "media-kind-mark is-video"],
          ["A", post.url, "media-kind-mark is-video"],
        ],
      )
      await click(grid[0])
      assert.deepEqual(
        opened.at(-1)!.items.map((entry) => [entry.id, entry.href ?? null]),
        [
          ["x-clip", null],
          ["x-later", post.url],
        ],
      )
      // A quote's cached GIF opens the viewer too.
      const quoted = note.querySelector(".post-quote-media .media-opener")!
      assert.equal(quoted.tagName, "BUTTON")
      // The viewer plays the video with its controls and loops the GIF
      // without sound, each over its still.
      const videos = [
        ...root!.container.querySelectorAll(".viewer video"),
      ] as HTMLVideoElement[]
      assert.deepEqual(
        videos.map((video) => [
          video.getAttribute("src"),
          video.getAttribute("poster"),
          video.hasAttribute("controls"),
          video.loop,
          video.muted,
        ]),
        [
          [
            "/media/x-clip-file?v=synthetic",
            "/media/x-clip?v=synthetic",
            true,
            false,
            false,
          ],
          [
            "/media/x-quoted-file?v=synthetic",
            "/media/x-quoted?v=synthetic",
            false,
            true,
            true,
          ],
        ],
      )
      assert.equal(
        root!.container.querySelectorAll(".viewer a, .viewer img").length,
        0,
      )
    } finally {
      if (root) await act(async () => root!.unmount())
      globals.IS_REACT_ACT_ENVIRONMENT = previous.act
      globals.ResizeObserver = previous.ResizeObserver
      globals.getComputedStyle = previous.getComputedStyle
    }
  })
})
