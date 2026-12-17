import { type TestContext } from "node:test"
import { act, createElement } from "react"
import { render, type Rendered } from "./dom.ts"

/**
 * Mounts the board's dashboard hook under a mocked clock, window, document,
 * fetch and, with `withStream`, EventSource, and returns the controls the
 * request tests drive it with.
 */
export const dashboardFixture =
  (useDashboard: (now: number) => any) =>
  async (
    context: TestContext,
    controlCalendar = false,
    withStream = false,
    storage?: Map<string, string>,
  ) => {
    context.mock.timers.enable({
      apis: ["Date", "setTimeout"],
      now: new Date("2025-01-01T00:00:00Z"),
    })
    const doc = Object.assign(new EventTarget(), {
      visibilityState: "visible",
    })
    const win = Object.assign(new EventTarget(), {
      setTimeout,
      clearTimeout,
      // A browser without storage, unless a test gives it some.
      localStorage: storage && {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => storage.set(key, value),
      },
    })
    const previous = {
      window: globalThis.window,
      document: globalThis.document,
      act: (globalThis as any).IS_REACT_ACT_ENVIRONMENT,
      EventSource: (globalThis as any).EventSource,
    }
    // Without an EventSource the hook polls, as it does when the stream
    // is unavailable.
    const streams: FakeEventSource[] = []
    class FakeEventSource {
      static CONNECTING = 0
      static OPEN = 1
      static CLOSED = 2
      readyState = 0
      onmessage: ((event: { data: string }) => void) | null = null
      onerror: (() => void) | null = null
      url: string
      constructor(url: string) {
        this.url = url
        streams.push(this)
      }
      close() {
        this.readyState = 2
      }
      async emit(revision: number) {
        this.readyState = 1
        await act(async () => this.onmessage?.({ data: String(revision) }))
      }
      async fail(refused = false) {
        this.readyState = refused ? 2 : 0
        await act(async () => this.onerror?.())
      }
    }
    if (withStream) context.mock.method(Math, "random", () => 0.5)
    Object.assign(globalThis, {
      window: win,
      document: doc,
      IS_REACT_ACT_ENVIRONMENT: true,
      EventSource: withStream ? FakeEventSource : undefined,
    })
    const requests: {
      url: string
      signal: AbortSignal
      resolve: (response: Response) => void
      reject: (error: Error) => void
    }[] = []
    const calendarRequests: typeof requests = []
    let calendarRevision = 0
    context.mock.method(
      globalThis,
      "fetch",
      (url: RequestInfo | URL, options: { signal: AbortSignal }) => {
        if (String(url).startsWith("/api/calendar") && controlCalendar)
          return new Promise<Response>((resolve, reject) =>
            calendarRequests.push({
              url: String(url),
              signal: options.signal,
              resolve,
              reject,
            }),
          )
        if (String(url).startsWith("/api/calendar"))
          return Promise.resolve({
            ok: true,
            status: 200,
            json: async () => ({
              events: [],
              scheduleImages: [],
              adjacent: { previous: null, next: null },
              total: 0,
              page: 1,
              hasNext: false,
              revision: calendarRevision,
              dayCounts: {},
            }),
          } as Response)
        return new Promise<Response>((resolve, reject) =>
          requests.push({
            url: String(url),
            signal: options.signal,
            resolve,
            reject,
          }),
        )
      },
    )
    let value: any
    let root: Rendered
    function Probe() {
      value = useDashboard(Date.parse("2025-01-01T00:00:00Z"))
      return null
    }
    await act(async () => {
      root = render(createElement(Probe))
    })
    const tick = async (ms: number) =>
      act(async () => context.mock.timers.tick(ms))
    const respond = async (index: number, payload: any) => {
      if (payload.meta?.revision != null)
        calendarRevision = payload.meta.revision
      return act(async () =>
        requests[index].resolve({
          ok: true,
          status: 200,
          json: async () => payload,
        } as Response),
      )
    }
    const reject = async (index: number) =>
      act(async () => requests[index].reject(new Error("Synthetic outage")))
    const respondCalendar = async (index: number, payload: any) =>
      act(async () =>
        calendarRequests[index].resolve({
          ok: true,
          status: 200,
          json: async () => payload,
        } as Response),
      )
    const unmount = async () => {
      await act(async () => root.unmount())
      Object.assign(globalThis, {
        window: previous.window,
        document: previous.document,
        IS_REACT_ACT_ENVIRONMENT: previous.act,
        EventSource: previous.EventSource,
      })
    }
    return {
      requests,
      calendarRequests,
      streams,
      respondCalendar,
      doc,
      win,
      tick,
      respond,
      reject,
      unmount,
      current: () => value,
    }
  }

export const projection = (nextTransitionAt: string | null = null) => ({
  version: 1,
  nextTransitionAt,
  focus: { eventIds: [], videoIds: [] },
  spotlight: null,
  sales: [],
  shelf: {
    leadId: null,
    leadIsFeatured: false,
    reservations: [],
    works: [],
    archives: [],
    shorts: [],
  },
})
export const snapshot = (revision: number) => ({
  profile: { displayName: `Snapshot ${revision}` },
  projection: projection(),
  meta: { revision },
})
