import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement } from "react"
import { createServer } from "vite"
import { click, render, type Rendered } from "./dom.ts"

test("the Posts page saves the deleted posts switch, reads the list again and filters by archive accounts", async () => {
  const vite = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  const previous = (globalThis as any).IS_REACT_ACT_ENVIRONMENT
  let root: Rendered | undefined
  try {
    const { PostsView } = await vite.ssrLoadModule("/src/admin/views/posts.tsx")
    const { AdminContext } = await vite.ssrLoadModule(
      "/src/admin/use-admin-data.ts",
    )
    const { AppSettingsProvider } = await vite.ssrLoadModule(
      "/src/app-settings.tsx",
    )
    await vite.close()
    ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true
    const saved: boolean[] = []
    let reads = 0
    const context = {
      revision: 0,
      act: async (call: () => Promise<unknown>) => call(),
      notify: () => {},
      fail: (error: unknown) => {
        throw error
      },
      api: {
        sources: async () => ({
          x: {
            accounts: [{ account: "example" }],
            archiveAccounts: ["EXAMPLE", "earlier_synthetic"],
          },
        }),
        postSettings: async () => ({ showDeleted: true }),
        updatePostSettings: async (settings: { showDeleted: boolean }) => {
          saved.push(settings.showDeleted)
          return settings
        },
        translations: async () => ({ counts: {} }),
        posts: async () => {
          reads += 1
          return { items: [], page: 1, total: 0, totalPages: 0 }
        },
      },
    }
    await act(async () => {
      root = render(
        createElement(
          AppSettingsProvider,
          null,
          createElement(
            AdminContext.Provider,
            { value: context },
            createElement(PostsView, { tab: "", navigate: () => {} }),
          ),
        ),
      )
    })
    const find = (selector: string) => root!.container.querySelector(selector)
    const toggle = () =>
      find('.adm-page-actions input[role="switch"]') as HTMLInputElement

    assert.equal(toggle().checked, true)
    const before = reads
    await click(toggle())
    assert.deepEqual(saved, [false])
    assert.equal(toggle().checked, false)
    // The posts' public state follows the setting, so the list reads again.
    assert.ok(reads > before)

    // The account filter offers the synchronized accounts, then the
    // archive-only ones, each once.
    await click(find('[aria-haspopup="listbox"]'))
    const options = [
      ...root!.container.querySelectorAll('[role="option"]'),
    ].map((option) => option.textContent)
    assert.deepEqual(options.slice(1), ["@example", "@earlier_synthetic"])
  } finally {
    if (root) await act(async () => root!.unmount())
    ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = previous
    await vite.close()
  }
})
