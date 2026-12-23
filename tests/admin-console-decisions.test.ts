import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement, type ReactNode } from "react"
import { createServer, type ViteDevServer } from "vite"
import type {
  AccountAvatarItem,
  AdminEvent,
  EventInput,
} from "../src/admin/types.ts"
import { click, enter, render, type Rendered } from "./dom.ts"

// The longest cancellation reason the admin API accepts, in UTF-16 units.
const reasonLimit = 500

/** A suspected cancellation of a sale period with a close date and time. */
function suspectedSale(patch: Partial<AdminEvent> = {}): AdminEvent {
  return {
    id: "event-synthetic-sale",
    source: "x",
    title: "Synthetic goods",
    detail: null,
    startsOn: "2026-11-02",
    startsAt: null,
    endsAt: "2026-11-22T14:59:00.000Z",
    endsOn: "2026-11-22",
    timePrecision: "unknown",
    status: null,
    eventType: "sale",
    tag: null,
    tagSource: null,
    url: "https://example.invalid/goods",
    provenance: "automatic",
    manualLocked: false,
    confidence: 0.9,
    cancellationStatus: "llm_suspected",
    cancellationSource: "llm",
    cancellationReason: null,
    // Longer than the reason limit, and a cut at the limit would split a
    // surrogate pair.
    cancellationEvidence: "x" + "\u{1F3AB}".repeat(300),
    cancellationConfidence: 0.8,
    cancellationAt: "2026-11-01T00:00:00.000Z",
    deletedAt: null,
    createdAt: "2026-10-30T00:00:00.000Z",
    updatedAt: "2026-11-01T00:00:00.000Z",
    mergedInto: null,
    mergedIntoTitle: null,
    mergeSource: null,
    mergeReason: null,
    mergedAt: null,
    hiddenByPosts: false,
    platforms: [],
    review: { kind: "suspected", reasons: [] },
    ...patch,
  }
}

async function loadModules() {
  const vite: ViteDevServer = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  try {
    const [parts, review, own, data, settings] = await Promise.all([
      vite.ssrLoadModule("/src/admin/views/schedule-parts.tsx"),
      vite.ssrLoadModule("/src/admin/views/review-schedule.tsx"),
      vite.ssrLoadModule("/src/admin/views/profile-own-accounts.tsx"),
      vite.ssrLoadModule("/src/admin/use-admin-data.ts"),
      vite.ssrLoadModule("/src/app-settings.tsx"),
    ])
    return { parts, review, own, data, settings }
  } finally {
    await vite.close()
  }
}

const modules = await loadModules()

/** Renders a console view with a stand-in for the admin data hook. */
async function mount(api: Record<string, unknown>, view: ReactNode) {
  const previous = (globalThis as any).IS_REACT_ACT_ENVIRONMENT
  ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true
  const context = {
    revision: 0,
    act: async (call: () => Promise<unknown>) => call(),
    notify: () => {},
    fail: (error: unknown) => {
      throw error
    },
    refreshOverview: async () => {},
    api,
  }
  let root: Rendered | undefined
  await act(async () => {
    root = render(
      createElement(
        modules.settings.AppSettingsProvider,
        null,
        createElement(
          modules.data.AdminContext.Provider,
          { value: context },
          view,
        ),
      ),
    )
    await new Promise((resolve) => setImmediate(resolve))
  })
  return {
    container: root!.container,
    button: (label: string) => {
      const found = [...root!.container.querySelectorAll("button")].find(
        (item) => item.textContent?.trim() === label,
      )
      assert.ok(found, `expected a ${label} button`)
      return found
    },
    unmount: async () => {
      await act(async () => root!.unmount())
      ;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = previous
    },
  }
}

/** The sale's writable fields that every decision has to send back. */
function assertKeepsSale(input: EventInput) {
  assert.equal(input.eventType, "sale")
  assert.equal(input.startsOn, "2026-11-02")
  assert.equal(input.startsAt, "")
  assert.equal(input.endsOn, "2026-11-22")
  assert.equal(input.endsAt, "2026-11-22T14:59:00.000Z")
  assert.equal(input.url, "https://example.invalid/goods")
}

function assertReasonFits(reason: string | undefined) {
  assert.ok(reason, "expected a cancellation reason")
  assert.ok(reason.length <= reasonLimit, `reason is ${reason.length} units`)
  assert.doesNotMatch(
    reason,
    /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/,
    "reason splits a surrogate pair",
  )
}

test("the schedule row's cancellation decisions keep a sale's close date and a reason the API accepts", async () => {
  const saved: EventInput[] = []
  const api = {
    updateEvent: async (_id: string, input: EventInput) => {
      saved.push(input)
      return suspectedSale()
    },
  }
  const view = await mount(
    api,
    createElement(
      "ul",
      null,
      createElement(modules.parts.EventRow, {
        event: suspectedSale(),
        onEdit: () => {},
        onMerge: () => {},
        onChanged: () => {},
      }),
    ),
  )
  try {
    await click(view.button("admin.review.confirmCancelled"))
    assert.equal(saved.length, 1)
    assertKeepsSale(saved[0])
    assert.equal(saved[0].cancellationStatus, "manual_confirmed")
    assertReasonFits(saved[0].cancellationReason)
    assert.ok(saved[0].cancellationReason!.startsWith("x\u{1F3AB}"))

    await click(view.button("admin.review.notCancelled"))
    assert.equal(saved.length, 2)
    assertKeepsSale(saved[1])
    assert.equal(saved[1].cancellationStatus, "none")
    assert.equal(saved[1].cancellationReason, "")
  } finally {
    await view.unmount()
  }
})

test("the review queue's cancellation card keeps a sale's close date", async () => {
  const saved: EventInput[] = []
  const api = {
    scheduleAttention: async () => ({
      today: "2026-11-04",
      weeks: [
        { weekStart: "2026-11-02", images: [], events: [suspectedSale()] },
      ],
      undated: [],
      truncated: false,
    }),
    updateEvent: async (_id: string, input: EventInput) => {
      saved.push(input)
      return suspectedSale()
    },
  }
  const view = await mount(
    api,
    createElement(modules.review.ScheduleAttentionQueue, {
      navigate: () => {},
    }),
  )
  try {
    const reason = view.container.querySelector(".adm-decision-bar input")
    assert.ok(reason, "expected the reason field")
    await enter(reason, "Synthetic reason")
    await click(view.button("admin.review.confirmCancelled"))
    assert.equal(saved.length, 1)
    assertKeepsSale(saved[0])
    assert.equal(saved[0].cancellationStatus, "manual_confirmed")
    assert.equal(saved[0].cancellationReason, "Synthetic reason")

    await click(view.button("admin.review.notCancelled"))
    assert.equal(saved.length, 2)
    assertKeepsSale(saved[1])
    assert.equal(saved[1].cancellationStatus, "none")
  } finally {
    await view.unmount()
  }
})

test("a Bilibili own account's avatar actions use the Bilibili routes", async () => {
  const account: AccountAvatarItem = {
    source: "bilibili",
    accountKey: "1000001",
    accountHandle: "1000001",
    role: "own",
    keywords: [],
    mode: "auto",
    activeCandidateId: "cand-ready",
    publicUrl: null,
    updatedAt: "2026-11-01T00:00:00.000Z",
    candidates: [
      {
        id: "cand-pending",
        origin: "sync",
        sourceUrl: "https://example.invalid/face-new.png",
        status: "pending",
        isActive: false,
        mimeType: null,
        byteSize: null,
        sha256: null,
        width: null,
        height: null,
        lastError: null,
        previewUrl: null,
        createdAt: "2026-11-02T00:00:00.000Z",
        updatedAt: "2026-11-02T00:00:00.000Z",
      },
      {
        id: "cand-ready",
        origin: "sync",
        sourceUrl: "https://example.invalid/face.png",
        status: "ready",
        isActive: true,
        mimeType: "image/png",
        byteSize: 512,
        sha256: "a".repeat(64),
        width: 128,
        height: 128,
        lastError: null,
        previewUrl:
          "/api/admin/account-avatars/bilibili/1000001/candidates/cand-ready/preview",
        createdAt: "2026-11-01T00:00:00.000Z",
        updatedAt: "2026-11-01T00:00:00.000Z",
      },
    ],
  } as AccountAvatarItem
  const calls: string[] = []
  const mutation = { item: account, items: [account] }
  const api = {
    applyAccountAvatarToProfile: async (
      source: string,
      key: string,
      id?: string,
    ) => {
      calls.push(`apply:${source}/${key}/${id}`)
      return { ...mutation, profile: { items: [], active: {} } }
    },
    discoverAccountAvatar: async (source: string, key: string) => {
      calls.push(`discover:${source}/${key}`)
      return mutation
    },
    downloadAccountAvatarCandidate: async (
      source: string,
      key: string,
      id: string,
    ) => {
      calls.push(`download:${source}/${key}/${id}`)
      return mutation
    },
  }
  const view = await mount(
    api,
    createElement(modules.own.OwnAccountAvatarCard, {
      account,
      activeSiteAvatar: null,
      onAccountsState: () => {},
      onProfileState: () => {},
    }),
  )
  try {
    await click(view.button("admin.profile.useSiteAvatar"))
    await click(view.button("admin.avatars.discover"))
    await click(view.button("admin.avatars.download"))
    assert.deepEqual(calls, [
      "apply:bilibili/1000001/cand-ready",
      "discover:bilibili/1000001",
      "download:bilibili/1000001/cand-pending",
    ])
    // A Bilibili account is named by its source, not as an X handle.
    assert.doesNotMatch(view.container.textContent!, /@1000001/)
  } finally {
    await view.unmount()
  }
})
