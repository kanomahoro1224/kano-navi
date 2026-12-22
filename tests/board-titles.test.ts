import assert from "node:assert/strict"
import path from "node:path"
import test from "node:test"
import { act, createElement } from "react"
import { createServer } from "vite"
import type { ScheduleEvent, Translations } from "../src/types.ts"
import { cleanVideoTitle } from "../src/dashboard/format.ts"
import { browser, click, render, type Rendered } from "./dom.ts"

const vite = await createServer({
  configFile: false,
  envDir: false,
  server: { middlewareMode: true, watch: null, ws: false },
  optimizeDeps: { noDiscovery: true, include: [] },
  resolve: { alias: { "@": path.resolve("src") } },
})
const load = (id: string): Promise<any> => vite.ssrLoadModule(`/src/${id}`)
const { AppSettingsProvider, PageMessagesProvider, useAppSettings } =
  await load("app-settings.tsx")
const { dashboardMessages } = await load("dashboard/dashboard-i18n.ts")
const { SaleStrip } = await load("dashboard/components/sale-strip.tsx")
const { TranslatedTitle } = await load(
  "dashboard/components/translated-title.tsx",
)
await vite.close()
;(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true

async function show(component: any, props: object) {
  function Harness() {
    const { locale, t } = useAppSettings()
    return createElement(component, { ...props, locale, t })
  }
  let root: Rendered | undefined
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
  return root!
}

test("a title loses her own credit, however a translation writes it", () => {
  for (const credit of [
    "【鹿乃まほろ/ミリプロ】",
    "【 鹿乃まほろ ／ ミリプロ 】",
    "【鹿乃真寻/MiliPro】",
    "【Kano Mahoro/MILLIPRO】",
    "[Kano Mahoro / MiriPro]",
    "[Mahoro Kano/Million Production]",
  ])
    assert.equal(
      cleanVideoTitle(`Synthetic talk ${credit}`),
      "Synthetic talk",
      credit,
    )
  assert.equal(
    cleanVideoTitle("Synthetic【鹿乃まほろ/ミリプロ】part 2"),
    "Synthetic part 2",
  )
})

test("a title keeps credits that name anyone else, and other brackets", () => {
  for (const title of [
    "Synthetic song【鹿乃まほろ/Synthetic Guest/Another Guest】",
    "Synthetic song【鹿乃/Synthetic Label】",
    "Synthetic song【Synthetic Guest/ミリプロ】",
    "[Minecraft] Synthetic talk【members】",
  ])
    assert.equal(cleanVideoTitle(title), title)
})

const translations = (fields: object): Translations =>
  ({
    en: { text: "Synthetic wording", ...fields },
  }) as unknown as Translations

test("the translation switch names AI in letters and other origins by icon", async () => {
  for (const [fields, letters, icons] of [
    [{ origin: "machine" }, "AI", 0],
    [{ origin: "platform", platform: "youtube" }, "", 2],
    [{ origin: "manual" }, "", 1],
  ] as const) {
    const root = await show(TranslatedTitle, {
      className: "synthetic-title",
      title: "合成の題名",
      sourceLanguage: "ja",
      translations: translations(fields),
      href: "https://video.example.test/synthetic",
    })
    const mark = root.container.querySelector(".translation-mark")!
    const wording = () =>
      root.container.querySelector(".translated-title-text")?.textContent
    assert.equal(mark.textContent, letters)
    assert.equal(mark.querySelectorAll("svg").length, icons)
    assert.ok(mark.getAttribute("aria-label"))

    assert.equal(wording(), "Synthetic wording")
    assert.equal(mark.getAttribute("aria-pressed"), "true")
    await click(mark)
    assert.equal(wording(), "合成の題名")
    assert.equal(mark.getAttribute("aria-pressed"), "false")
    await click(mark)
    assert.equal(wording(), "Synthetic wording")
    await act(async () => root.unmount())
  }
})

const sale = (id: string): ScheduleEvent => ({
  id,
  source: "x",
  title: `Synthetic goods ${id}`,
  detail: null,
  startsOn: "2026-11-02",
  startsAt: null,
  endsAt: null,
  endsOn: "2026-11-22",
  timezone: "Asia/Tokyo",
  timePrecision: "unknown",
  status: "scheduled",
  eventType: "sale",
  url: `https://shop.example.test/${id}`,
  provenance: "automatic",
  manualLocked: false,
  isUpcoming: true,
  cancellationStatus: "none",
  view: {
    state: "open",
    typeCode: "sale",
    activityCode: null,
    activityContext: "",
    isWork: false,
    calendarEntries: [],
  },
})

test("the on-sale list keeps two sales beside the ticket and three below it", async () => {
  const ids = ["a", "b", "c"]
  const showSales = (salesIds: string[]) =>
    show(SaleStrip, { events: ids.map(sale), salesIds })
  const cards = (root: Rendered) =>
    root.container.querySelectorAll(".sale-strip-list .sale-card").length
  const all = (root: Rendered) =>
    root.container.querySelector(".sale-strip-all")?.textContent

  await act(async () => browser.happyDOM.setViewport({ width: 1280 }))
  let root = await showSales(ids)
  assert.equal(cards(root), 2)
  assert.match(all(root) || "", /3/u)
  await click(root.container.querySelector(".sale-strip-all"))
  assert.equal(
    browser.document.querySelectorAll(".sale-sheet-list .sale-card").length,
    3,
  )
  await act(async () => root.unmount())

  await act(async () => browser.happyDOM.setViewport({ width: 800 }))
  root = await showSales(ids)
  assert.equal(cards(root), 3)
  assert.equal(all(root), undefined)
  await act(async () => root.unmount())

  root = await showSales([])
  assert.equal(root.container.childElementCount, 0)
  await act(async () => root.unmount())
})
