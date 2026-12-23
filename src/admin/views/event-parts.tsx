import { useState } from "react"
import { Combine, EyeOff, Lock, Sparkles, Split } from "lucide-react"

import { useAppSettings } from "@/app-settings"
import { formatDay, formatTime, japanDay } from "@/admin/format"
import { isLiveRoomLink } from "@/admin/types"
import type { AdminEvent, EventInput } from "@/admin/types"
import { Badge, Button, Loading, Modal } from "@/admin/ui"
import { useAdmin, useResource } from "@/admin/use-admin-data"

/** The longest cancellation reason the admin API accepts, in UTF-16 units. */
export const cancellationReasonLimit = 500

/** The writable fields of a stored event, for a save that keeps them. */
export function eventToInput(event: AdminEvent): EventInput {
  const sale = event.eventType === "sale"
  return {
    title: event.title,
    detail: event.detail || "",
    startsOn: event.startsOn,
    startsAt: event.startsAt || "",
    endsAt: event.endsAt || "",
    // Only a sale has a close date; its close time falls on that date.
    endsOn: sale ? event.endsOn || japanDay(event.endsAt) : "",
    timePrecision: event.startsAt ? event.timePrecision : undefined,
    eventType: event.eventType || "event",
    tag: event.tag || "",
    status: event.status || "",
    // A stored live-room link reads as no link of a bilibili entry.
    url:
      event.url &&
      isLiveRoomLink(event.url) &&
      !event.platforms?.includes("other")
        ? ""
        : event.url || "",
    platforms: event.platforms || [],
    cancellationStatus: event.cancellationStatus,
    cancellationReason: event.cancellationReason || "",
  }
}

/** Text cut to the reason limit, never inside a surrogate pair. */
function fitReason(text: string) {
  const trimmed = text.trim()
  if (trimmed.length <= cancellationReasonLimit) return trimmed
  let end = cancellationReasonLimit
  const last = trimmed.charCodeAt(end - 1)
  if (last >= 0xd800 && last <= 0xdbff) end -= 1
  return trimmed.slice(0, end).trimEnd()
}

/**
 * A cancellation decision as a save of the whole entry: every writable
 * field as stored, the decision and, for a confirmation, its reason within
 * the API's limit.
 */
export function cancellationDecision(
  event: AdminEvent,
  status: "manual_confirmed" | "none",
  reason = "",
): EventInput {
  return {
    ...eventToInput(event),
    cancellationStatus: status,
    cancellationReason: status === "manual_confirmed" ? fitReason(reason) : "",
  }
}

/** Japan date and, only when known, its time; date-only entries never gain one. */
export function EventWhen({ event }: { event: AdminEvent }) {
  const { t, locale } = useAppSettings()
  return (
    <span className="adm-when">
      <strong>{formatDay(event.startsOn, locale)}</strong>
      <small>
        {event.startsAt
          ? `${event.timePrecision === "approximate" ? "~" : ""}${formatTime(event.startsAt, locale)}${
              event.endsAt ? `–${formatTime(event.endsAt, locale)}` : ""
            } JST`
          : t("admin.event.dateOnly")}
      </small>
    </span>
  )
}

export function ProvenanceBadge({ event }: { event: AdminEvent }) {
  const { t } = useAppSettings()
  return event.provenance === "manual" || event.manualLocked ? (
    <Badge tone="sky" icon={Lock}>
      {t("admin.event.manual")}
    </Badge>
  ) : (
    <Badge tone="lavender" icon={Sparkles}>
      {t("admin.event.automatic")}
    </Badge>
  )
}

/** A merged duplicate names the entry it is hidden behind; an undone merge
 * says the entry is kept apart from automatic merging. */
export function MergeBadge({ event }: { event: AdminEvent }) {
  const { t } = useAppSettings()
  if (event.mergedInto)
    return (
      <Badge tone="lavender" icon={Combine} className="adm-merge-badge">
        <span title={event.mergeReason || undefined}>
          {t("admin.event.mergedInto", {
            title: event.mergedIntoTitle || event.mergedInto,
          })}
        </span>
      </Badge>
    )
  if (event.mergeSource === "manual")
    return <Badge icon={Split}>{t("admin.event.keptSeparate")}</Badge>
  return null
}

/** An automatic entry the public pages leave out because every source post
 * is hidden. */
export function HiddenByPostsBadge({ event }: { event: AdminEvent }) {
  const { t } = useAppSettings()
  if (!event.hiddenByPosts || event.deletedAt) return null
  return (
    <Badge tone="danger" icon={EyeOff}>
      <span title={t("admin.event.hiddenByPostsHint")}>
        {t("admin.event.hiddenByPosts")}
      </span>
    </Badge>
  )
}

/** The Japan date `days` away from `day`. */
export function shiftDay(day: string, days: number) {
  const date = new Date(`${day}T12:00:00+09:00`)
  date.setUTCDate(date.getUTCDate() + days)
  return japanDay(date.toISOString())
}

/**
 * Hides an entry behind another one the board shows, as an operator decision
 * automatic merging never changes. It offers the visible entries from the day
 * before to the day after, since an X post's date can be a day off.
 */
export function EventMergeDialog({
  event,
  onClose,
}: {
  event: AdminEvent
  onClose: (merged?: boolean) => void
}) {
  const { t, locale } = useAppSettings()
  const { api, act } = useAdmin()
  const [busy, setBusy] = useState("")
  const candidates = useResource(
    () =>
      api.events({
        from: shiftDay(event.startsOn, -1),
        to: shiftDay(event.startsOn, 1),
        merge: "visible",
        order: "asc",
        pageSize: 50,
      }),
    [event.id, event.startsOn],
  )
  const items = (candidates.data?.items ?? []).filter(
    (item) => item.id !== event.id,
  )
  const merge = async (into: string) => {
    setBusy(into)
    const result = await act(
      () => api.mergeEvent(event.id, into),
      "admin.notice.eventMerged",
    )
    setBusy("")
    if (result) onClose(true)
  }
  return (
    <Modal
      open
      className="adm-event-merge"
      title={t("admin.schedule.merge.title")}
      onClose={() => onClose()}
    >
      <p className="adm-muted">
        {t("admin.schedule.merge.hint", {
          title: event.title,
          day: formatDay(event.startsOn, locale),
        })}
      </p>
      {!candidates.data ? (
        <Loading />
      ) : items.length ? (
        <ul className="adm-merge-candidates">
          {items.map((item) => (
            <li key={item.id}>
              <span className="adm-merge-video-body">
                <strong>{item.title}</strong>
                <small>
                  {formatDay(item.startsOn, locale)} ·{" "}
                  {item.startsAt
                    ? `${formatTime(item.startsAt, locale)} JST`
                    : t("admin.event.dateOnly")}{" "}
                  · {t(`admin.event.type.${item.eventType || "event"}`)} ·{" "}
                  {t(`admin.schedule.merge.source.${item.source}`)}
                </small>
              </span>
              <Button
                size="sm"
                icon={Combine}
                busy={busy === item.id}
                disabled={Boolean(busy)}
                onClick={() => merge(item.id)}
              >
                {t("admin.schedule.merge.action")}
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="adm-muted">{t("admin.schedule.merge.none")}</p>
      )}
    </Modal>
  )
}

/**
 * The platforms the board shows for an entry. One that is not announced
 * (lent by a merged entry, or a simulcast the live room observed) is dashed,
 * and one a source default gave is italic; the title says which.
 */
export function PlatformBadges({ event }: { event: AdminEvent }) {
  const { t } = useAppSettings()
  const announced = event.platforms || []
  const shown = event.shownPlatforms?.length ? event.shownPlatforms : announced
  return (
    <>
      {shown.map((platform) => {
        const name = t(`admin.event.platform.${platform}`)
        const observed = !announced.includes(platform)
        const title = observed
          ? t("admin.event.platform.observed", { platform: name })
          : event.platformsInferred
            ? t("admin.event.platform.inferred", { platform: name })
            : undefined
        return (
          <span key={platform} title={title}>
            <Badge
              tone="sky"
              className={
                observed
                  ? "adm-badge-observed"
                  : event.platformsInferred
                    ? "adm-badge-inferred"
                    : undefined
              }
            >
              {name}
            </Badge>
          </span>
        )
      })}
    </>
  )
}

export function CancellationBadge({ event }: { event: AdminEvent }) {
  const { t } = useAppSettings()
  if (event.cancellationStatus === "manual_confirmed")
    return <Badge tone="danger">{t("admin.event.cancelled")}</Badge>
  if (event.cancellationStatus === "llm_suspected")
    return <Badge tone="honey">{t("admin.event.suspected")}</Badge>
  return null
}
