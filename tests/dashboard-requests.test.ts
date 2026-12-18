import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act } from "react"
import { createServer } from "vite"
import { dashboardFixture, projection, snapshot } from "./dashboard-hook.ts"

test("dashboard hook recovers, coordinates requests and releases its resources", async (t) => {
  // Load the actual hook with its normal frontend imports, without the runtime
  // Vite plugin, .env loading, a listener or the operator database.
  const vite = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  try {
    const { useDashboard } = await vite.ssrLoadModule(
      "/src/dashboard/use-dashboard.ts",
    )
    // Keep Vite's real watcher/optimizer timers outside the mocked clock.
    await vite.close()
    const setup = dashboardFixture(useDashboard)
    const calendarPage = (
      page: number,
      liveStatus: string | null,
      hasNext = false,
    ) => ({
      events: [{ id: `event-${page}`, liveStatus }],
      scheduleImages: [],
      adjacent: { previous: null, next: null },
      total: 2,
      page,
      hasNext,
      revision: 1,
      dayCounts: {},
    })

    await t.test(
      "manual snapshot refresh updates every loaded calendar page at the same revision",
      async (context) => {
        const fixture = await setup(context, true)
        const states = () =>
          fixture
            .current()
            .calendar.events.map((event: any) => event.liveStatus)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.respondCalendar(0, calendarPage(1, "live", true))
          assert.equal(fixture.calendarRequests.length, 1)
          assert.equal(fixture.current().snapshotVersion, 1)
          await act(async () => void fixture.current().loadMoreCalendar())
          await fixture.respondCalendar(1, calendarPage(2, "upcoming"))
          await act(async () => void fixture.current().reload())
          await fixture.respond(1, snapshot(1))
          assert.equal(fixture.current().snapshotVersion, 2)
          await fixture.respondCalendar(2, calendarPage(1, null, true))
          assert.deepEqual(states(), ["live", "upcoming"])
          assert.match(fixture.calendarRequests[3].url, /&page=2$/)
          await fixture.respondCalendar(3, calendarPage(2, null))
          assert.deepEqual(states(), [null, null])
          assert.equal(fixture.current().calendar.page, 2)
          assert.equal(fixture.current().calendar.revision, 1)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a snapshot during calendar pagination keeps a pending time refresh for the next poll",
      async (context) => {
        const fixture = await setup(context, true)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.respondCalendar(0, calendarPage(1, "live", true))
          await act(async () => void fixture.current().loadMoreCalendar())
          await act(async () => void fixture.current().reload())
          await fixture.respond(1, snapshot(1))
          assert.equal(fixture.calendarRequests.length, 2)
          assert.equal(fixture.calendarRequests[1].signal.aborted, false)
          await fixture.respondCalendar(1, calendarPage(2, "live"))
          await fixture.tick(30000)
          await fixture.respond(2, { revision: 1 })
          assert.equal(fixture.calendarRequests.length, 3)
          await fixture.respondCalendar(2, calendarPage(1, null, true))
          await fixture.respondCalendar(3, calendarPage(2, null))
          assert.deepEqual(
            fixture
              .current()
              .calendar.events.map((event: any) => event.liveStatus),
            [null, null],
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "only a week without a loaded snapshot reports calendar loading",
      async (context) => {
        const fixture = await setup(context, true)
        const emptyWeek = {
          ...calendarPage(1, null),
          events: [],
          total: 0,
        }
        try {
          await fixture.respond(0, snapshot(1))
          assert.equal(fixture.current().calendarLoading, true)
          await fixture.respondCalendar(0, emptyWeek)
          assert.equal(fixture.current().calendarLoading, false)
          // A background refresh of the same week keeps it rendered.
          await act(async () => void fixture.current().reload())
          await fixture.respond(1, snapshot(1))
          assert.equal(fixture.calendarRequests.length, 2)
          assert.equal(fixture.current().calendarLoading, false)
          await fixture.respondCalendar(1, emptyWeek)
          assert.equal(fixture.current().calendarLoading, false)
          // Another week has nothing loaded yet.
          await act(async () =>
            fixture
              .current()
              .setWeekStart(
                (week: Date) => new Date(week.getTime() + 7 * 864e5),
              ),
          )
          assert.equal(fixture.calendarRequests.length, 3)
          assert.equal(fixture.current().calendarLoading, true)
          await fixture.respondCalendar(2, emptyWeek)
          assert.equal(fixture.current().calendarLoading, false)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a week change keeps the loaded week, tagged with its range, until the new week arrives",
      async (context) => {
        const fixture = await setup(context, true)
        const nextWeek = (week: Date) => new Date(week.getTime() + 7 * 864e5)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.respondCalendar(0, calendarPage(1, null))
          const loaded = fixture.current().calendarShownRange
          assert.deepEqual(loaded, fixture.current().calendarRange)
          await act(async () => fixture.current().setWeekStart(nextWeek))
          // The old week's data stays paired with its own range.
          assert.equal(fixture.current().calendarLoading, true)
          assert.deepEqual(fixture.current().calendarShownRange, loaded)
          assert.notDeepEqual(fixture.current().calendarRange, loaded)
          assert.equal(fixture.current().calendar.events[0].id, "event-1")
          // A failure belongs to the week that failed.
          await act(async () =>
            fixture.calendarRequests[1].reject(new Error("Synthetic outage")),
          )
          assert.equal(fixture.current().calendarLoading, false)
          assert.ok(fixture.current().calendarError)
          await act(async () =>
            fixture
              .current()
              .setWeekStart(
                (week: Date) => new Date(week.getTime() - 7 * 864e5),
              ),
          )
          assert.equal(fixture.current().calendarError, null)
          assert.equal(fixture.current().calendarLoading, false)
          await act(async () => fixture.current().setWeekStart(nextWeek))
          const next = fixture.calendarRequests.at(-1)!
          await act(async () =>
            next.resolve({
              ok: true,
              status: 200,
              json: async () => ({
                ...calendarPage(1, null),
                events: [{ id: "event-next", liveStatus: null }],
              }),
            } as Response),
          )
          assert.equal(fixture.current().calendarLoading, false)
          assert.deepEqual(
            fixture.current().calendarShownRange,
            fixture.current().calendarRange,
          )
          assert.equal(fixture.current().calendar.events[0].id, "event-next")
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "first failure retries with bounded backoff, and later failures retain the known snapshot",
      async (context) => {
        const fixture = await setup(context)
        try {
          await fixture.reject(0)
          assert.equal(fixture.current().isLoading, false)
          assert.equal(fixture.current().isRefreshing, false)
          await fixture.tick(7999)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await fixture.reject(1)
          await fixture.tick(15999)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          await fixture.respond(2, snapshot(1))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          assert.equal(fixture.current().error, null)
          let reload: Promise<unknown> | undefined
          await act(async () => {
            reload = fixture.current().reload()
          })
          await fixture.reject(3)
          await reload
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          assert.equal(fixture.current().isRefreshing, false)
          await fixture.tick(8000)
          assert.equal(fixture.requests[4].url, "/api/dashboard?days=3")
          await fixture.respond(4, snapshot(2))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 2",
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "manual refresh supersedes an old revision response and duplicate refreshes share one snapshot",
      async (context) => {
        const fixture = await setup(context)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.tick(30000)
          assert.match(fixture.requests[1].url, /revision\?since=1$/)
          let first: Promise<unknown> | undefined
          let second: Promise<unknown> | undefined
          await act(async () => {
            first = fixture.current().reload()
            second = fixture.current().reload()
          })
          assert.equal(first, second)
          assert.equal(fixture.requests[1].signal.aborted, true)
          assert.equal(fixture.requests.length, 3)
          await fixture.respond(2, snapshot(3))
          await first
          // A mock transport deliberately ignores AbortSignal and completes late.
          await fixture.respond(1, { revision: 2, changed: true })
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 3",
          )
          assert.equal(fixture.requests.length, 3)
          await fixture.tick(30000)
          assert.match(fixture.requests[3].url, /revision\?since=3$/)
          await fixture.respond(3, { revision: 4 })
          assert.equal(fixture.requests.length, 5)
          await fixture.respond(4, snapshot(4))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 4",
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "the deadline covers a stalled JSON body; a late snapshot cannot replace recovery",
      async (context) => {
        const fixture = await setup(context)
        let finishBody: (payload: any) => void
        try {
          const body = new Promise((resolve) => {
            finishBody = resolve
          })
          await act(async () =>
            fixture.requests[0].resolve({ ok: true, json: () => body } as any),
          )
          await fixture.tick(15000)
          assert.equal(fixture.requests[0].signal.aborted, true)
          assert.match(fixture.current().error.message, /timed out/)
          assert.equal(fixture.current().isRefreshing, false)
          await fixture.tick(8000)
          await fixture.respond(1, snapshot(2))
          await act(async () => finishBody(snapshot(1)))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 2",
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "hidden pages pause polling; visibility and focus coalesce without bypassing outage backoff",
      async (context) => {
        const fixture = await setup(context)
        try {
          await fixture.respond(0, snapshot(1))
          fixture.doc.visibilityState = "hidden"
          fixture.doc.dispatchEvent(new Event("visibilitychange"))
          await fixture.tick(60000)
          assert.equal(fixture.requests.length, 1)
          fixture.doc.visibilityState = "visible"
          fixture.doc.dispatchEvent(new Event("visibilitychange"))
          fixture.win.dispatchEvent(new Event("focus"))
          await fixture.tick(0)
          assert.equal(fixture.requests.length, 2)
          await fixture.reject(1)
          for (let i = 0; i < 10; i++)
            fixture.win.dispatchEvent(new Event("focus"))
          await fixture.tick(7999)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          assert.equal(fixture.requests.length, 3)
          await fixture.respond(2, { revision: 1 })
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "unchanged revisions refresh the snapshot and calendar after one visible minute",
      async (context) => {
        const fixture = await setup(context, true)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.respondCalendar(0, calendarPage(1, "live"))
          // Without a revision stream, the revision is polled every 30s.
          await fixture.tick(29999)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.match(fixture.requests[1].url, /revision\?since=1$/)
          await fixture.respond(1, { revision: 1 })
          await fixture.tick(29999)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          assert.equal(fixture.requests[2].url, "/api/dashboard?days=3")
          await fixture.respond(2, snapshot(1))
          assert.equal(fixture.current().snapshotVersion, 2)
          assert.equal(fixture.calendarRequests.length, 2)
          await fixture.respondCalendar(1, calendarPage(1, null))
          assert.equal(fixture.current().calendar.events[0].liveStatus, null)
          assert.equal(fixture.current().error, null)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "unmount aborts the active request and removes polling and wake listeners",
      async (context) => {
        const fixture = await setup(context)
        await fixture.unmount()
        assert.equal(fixture.requests[0].signal.aborted, true)
        await fixture.tick(120000)
        fixture.doc.dispatchEvent(new Event("visibilitychange"))
        fixture.win.dispatchEvent(new Event("focus"))
        await fixture.tick(0)
        assert.equal(fixture.requests.length, 1)
        await fixture.respond(0, snapshot(9))
        assert.equal(fixture.requests.length, 1)
      },
    )

    const urls = (fixture: { requests: { url: string }[] }) =>
      fixture.requests.map((request) => request.url)

    await t.test(
      "a pushed change reads the snapshot after a jitter, and nothing polls the revision",
      async (context) => {
        const fixture = await setup(context, false, true)
        try {
          assert.equal(fixture.streams.length, 1)
          assert.equal(fixture.streams[0].url, "/api/dashboard/events")
          await fixture.respond(0, snapshot(1))
          await fixture.streams[0].emit(1)
          // Only the minute's revalidation runs between changes.
          await fixture.tick(59999)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await fixture.respond(1, snapshot(1))
          await fixture.streams[0].emit(2)
          await fixture.streams[0].emit(2)
          await fixture.tick(1499)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          assert.equal(fixture.requests[2].url, "/api/dashboard?days=3")
          await fixture.respond(2, snapshot(2))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 2",
          )
          await fixture.tick(10000)
          assert.equal(fixture.requests.length, 3)
          assert.ok(urls(fixture).every((url) => !url.includes("revision")))
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a snapshot is read again just after its next transition, and a passed one waits for the minute",
      async (context) => {
        const fixture = await setup(context, false, true)
        const transitionAt = "2025-01-01T00:00:10.000Z"
        const withTransition = (revision: number) => ({
          ...snapshot(revision),
          projection: projection(transitionAt),
        })
        try {
          await fixture.respond(0, withTransition(1))
          await fixture.streams[0].emit(1)
          await fixture.tick(10999)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          // A server clock behind this browser's still reports the same
          // transition; it is not read again before the minute.
          await fixture.respond(1, withTransition(1))
          await fixture.tick(59999)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          assert.equal(fixture.requests[2].url, "/api/dashboard?days=3")
          await fixture.respond(2, snapshot(1))
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a transition passed while the snapshot was in transit is read again at once",
      async (context) => {
        const fixture = await setup(context, false, true)
        try {
          await fixture.tick(3000)
          await fixture.respond(0, {
            ...snapshot(1),
            projection: projection("2025-01-01T00:00:02.000Z"),
          })
          await fixture.streams[0].emit(1)
          await fixture.tick(0)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await fixture.respond(1, snapshot(1))
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a change pushed during a snapshot read is read once that read ends",
      async (context) => {
        const fixture = await setup(context, false, true)
        try {
          await fixture.streams[0].emit(2)
          await fixture.respond(0, snapshot(1))
          await fixture.tick(1500)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await fixture.streams[0].emit(2)
          await fixture.respond(1, snapshot(2))
          await fixture.tick(3000)
          assert.equal(fixture.requests.length, 2)
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 2",
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "stream reconnects resending a revision keep failed snapshot reads on the backoff",
      async (context) => {
        const fixture = await setup(context, false, true)
        const unavailable = async (index: number) =>
          act(async () =>
            fixture.requests[index].resolve({
              ok: false,
              status: 503,
              json: async () => ({}),
            } as Response),
          )
        // A proxy that drops the stream every three seconds; each reconnect
        // resends the server's current revision.
        const reconnectFor = async (ms: number, revision: number) => {
          for (let left = ms; left > 0; left -= 3000) {
            await fixture.tick(Math.min(3000, left))
            await fixture.streams[0].fail()
            await fixture.streams[0].emit(revision)
          }
        }
        try {
          await unavailable(0)
          await fixture.streams[0].emit(1)
          await reconnectFor(7999, 1)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await unavailable(1)
          await reconnectFor(15999, 1)
          assert.equal(fixture.requests.length, 2)
          await fixture.tick(1)
          assert.equal(fixture.requests[2].url, "/api/dashboard?days=3")
          await unavailable(2)
          // A change pushed during the backoff waits for its read too, and
          // is read once a read succeeds behind it.
          await reconnectFor(31999, 2)
          assert.equal(fixture.requests.length, 3)
          await fixture.tick(1)
          assert.equal(fixture.requests[3].url, "/api/dashboard?days=3")
          await fixture.respond(3, snapshot(1))
          await fixture.tick(1499)
          assert.equal(fixture.requests.length, 4)
          await fixture.tick(1)
          assert.equal(fixture.requests[4].url, "/api/dashboard?days=3")
          await fixture.respond(4, snapshot(2))
          // Recovered, a pushed change reads after the usual jitter.
          await fixture.streams[0].emit(3)
          await fixture.tick(1499)
          assert.equal(fixture.requests.length, 5)
          await fixture.tick(1)
          assert.equal(fixture.requests[5].url, "/api/dashboard?days=3")
          await fixture.respond(5, snapshot(3))
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 3",
          )
          assert.equal(fixture.streams.length, 1)
          assert.ok(urls(fixture).every((url) => !url.includes("revision")))
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a hidden page closes the stream; a visible one reconnects and checks once",
      async (context) => {
        const fixture = await setup(context, false, true)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.streams[0].emit(1)
          fixture.doc.visibilityState = "hidden"
          fixture.doc.dispatchEvent(new Event("visibilitychange"))
          assert.equal(fixture.streams[0].readyState, 2)
          await fixture.tick(120000)
          assert.equal(fixture.requests.length, 1)
          assert.equal(fixture.streams.length, 1)
          fixture.doc.visibilityState = "visible"
          fixture.doc.dispatchEvent(new Event("visibilitychange"))
          fixture.win.dispatchEvent(new Event("focus"))
          assert.equal(fixture.streams.length, 2)
          await fixture.tick(0)
          assert.equal(fixture.requests[1].url, "/api/dashboard?days=3")
          await fixture.streams[1].emit(1)
          await fixture.respond(1, snapshot(1))
          await fixture.tick(5000)
          assert.equal(fixture.requests.length, 2)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "repeated stream errors fall back to 30s revision polling until the stream is retried",
      async (context) => {
        const fixture = await setup(context, false, true)
        try {
          await fixture.respond(0, snapshot(1))
          await fixture.streams[0].emit(1)
          // A message between errors means the stream recovered.
          await fixture.streams[0].fail()
          await fixture.streams[0].fail()
          await fixture.streams[0].emit(1)
          await fixture.streams[0].fail()
          await fixture.streams[0].fail()
          assert.notEqual(fixture.streams[0].readyState, 2)
          await fixture.streams[0].fail()
          assert.equal(fixture.streams[0].readyState, 2)
          await fixture.tick(29999)
          assert.equal(fixture.requests.length, 1)
          await fixture.tick(1)
          assert.match(fixture.requests[1].url, /revision\?since=1$/)
          // Polling answers every check until the stream is due again.
          for (let elapsed = 30000; elapsed < 300000; elapsed += 30000) {
            const index = fixture.requests.length - 1
            await fixture.respond(
              index,
              fixture.requests[index].url.includes("revision")
                ? { revision: 1 }
                : snapshot(1),
            )
            assert.equal(fixture.streams.length, 1)
            await fixture.tick(30000)
          }
          assert.equal(fixture.streams.length, 2)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a refused stream hands over to polling at once",
      async (context) => {
        const refused = await setup(context, false, true)
        try {
          await refused.respond(0, snapshot(1))
          await refused.streams[0].fail(true)
          await refused.tick(30000)
          assert.match(refused.requests[1].url, /revision\?since=1$/)
        } finally {
          await refused.unmount()
        }
      },
    )

    const CACHE_KEY = "kano-dashboard-snapshot-v1"
    const stored = (savedAt: string, value: unknown) =>
      new Map([
        [
          CACHE_KEY,
          JSON.stringify({ savedAt: Date.parse(savedAt), snapshot: value }),
        ],
      ])

    await t.test(
      "a snapshot without the supported projection is never shown and is read again",
      async (context) => {
        const fixture = await setup(context)
        const unsupported = (revision: number) => ({
          ...snapshot(revision),
          projection: { ...projection(), version: 2 },
        })
        const { projection: _, ...missing } = snapshot(2)
        try {
          await fixture.respond(0, unsupported(1))
          assert.ok(fixture.current().error)
          assert.equal(fixture.current().isUnavailable, true)
          assert.notEqual(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          // The retry under way does not bring the loading placeholders back.
          await fixture.tick(8000)
          assert.equal(fixture.current().isUnavailable, true)
          assert.equal(fixture.current().isLoading, false)
          await fixture.respond(1, snapshot(1))
          assert.equal(fixture.current().error, null)
          assert.equal(fixture.current().isUnavailable, false)
          // A profile without a cached avatar keeps the site's portrait.
          assert.equal(
            fixture.current().dashboard.profile.avatarUrl,
            "/assets/kano-avatar.jpg",
          )
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          // A known snapshot stays on screen while the read fails.
          await act(async () => void fixture.current().reload())
          await fixture.respond(2, missing)
          assert.ok(fixture.current().error)
          assert.equal(fixture.current().isUnavailable, false)
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a stored snapshot shows at once and the first read replaces and stores it",
      async (context) => {
        const storage = stored("2024-12-31T00:00:00Z", snapshot(1))
        const fixture = await setup(context, false, false, storage)
        try {
          assert.equal(fixture.current().isLoading, false)
          assert.equal(fixture.current().isRefreshing, true)
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          assert.match(fixture.requests[0].url, /^\/api\/dashboard\?days=/)
          await fixture.respond(0, snapshot(2))
          assert.equal(fixture.current().isRefreshing, false)
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 2",
          )
          assert.deepEqual(JSON.parse(storage.get(CACHE_KEY)!), {
            savedAt: Date.parse("2025-01-01T00:00:00Z"),
            snapshot: snapshot(2),
          })
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "a failed first read keeps the stored snapshot on screen",
      async (context) => {
        const storage = stored("2024-12-31T00:00:00Z", snapshot(1))
        const fixture = await setup(context, false, false, storage)
        try {
          await fixture.reject(0)
          assert.equal(fixture.current().isLoading, false)
          assert.ok(fixture.current().error)
          assert.equal(
            fixture.current().dashboard.profile.displayName,
            "Snapshot 1",
          )
          // The retry keeps it too, rather than returning to the placeholder.
          await fixture.tick(8000)
          assert.equal(fixture.requests.length, 2)
          assert.equal(fixture.current().isLoading, false)
        } finally {
          await fixture.unmount()
        }
      },
    )

    await t.test(
      "an old, malformed or unsupported stored snapshot leaves the placeholder",
      async (context) => {
        for (const storage of [
          stored("2024-12-24T23:59:59Z", snapshot(1)),
          stored("2024-12-31T00:00:00Z", { ...snapshot(1), posts: {} }),
          stored("2024-12-31T00:00:00Z", { ...snapshot(1), projection: null }),
          stored("2024-12-31T00:00:00Z", {
            ...snapshot(1),
            projection: { ...projection(), version: 2 },
          }),
          new Map([[CACHE_KEY, "{"]]),
        ]) {
          const fixture = await setup(context, false, false, storage)
          try {
            assert.equal(fixture.current().isLoading, true)
            assert.notEqual(
              fixture.current().dashboard.profile.displayName,
              "Snapshot 1",
            )
          } finally {
            await fixture.unmount()
            context.mock.timers.reset()
          }
        }
      },
    )

    await t.test("unmount closes the revision stream", async (context) => {
      const fixture = await setup(context, false, true)
      await fixture.respond(0, snapshot(1))
      await fixture.unmount()
      assert.equal(fixture.streams[0].readyState, 2)
      await fixture.streams[0].emit(2)
      await fixture.tick(5000)
      assert.equal(fixture.requests.length, 1)
    })
  } finally {
    await vite.close()
  }
})
