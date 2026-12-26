import { useState } from "react"
import { BellRing, Send, Trash2 } from "lucide-react"

import { useAppSettings } from "@/app-settings"
import type { ViewProps } from "@/admin"
import { japanStamp } from "@/admin/format"
import type { AdminPushDevice, AdminPushState } from "@/admin/types"
import {
  Badge,
  Button,
  Callout,
  ConfirmButton,
  Empty,
  Facts,
  FilterSelect,
  Loading,
  PageHeader,
  Panel,
} from "@/admin/ui"
import { useAdmin, useResource } from "@/admin/use-admin-data"

function DeviceRow({
  device,
  busy,
  onTest,
  onRemove,
}: {
  device: AdminPushDevice
  busy: boolean
  onTest: () => void
  onRemove: () => void
}) {
  const { t } = useAppSettings()
  const categories = [
    ["live", device.notifyLive],
    ["video", device.notifyVideo],
    ["post", device.notifyPost],
  ] as const
  return (
    <li className="adm-push-device">
      <div className="adm-push-device-main">
        <div className="adm-push-device-heading">
          <strong>{device.deviceId}</strong>
          {device.enabled ? (
            <Badge tone="leaf">{t("admin.pushKit.enabled")}</Badge>
          ) : (
            <Badge>{t("admin.pushKit.disabled")}</Badge>
          )}
        </div>
        <code className="adm-push-token">{device.token}</code>
        <div className="adm-chip-row">
          <Badge tone="sky">{device.platform}</Badge>
          {device.locale ? <Badge>{device.locale}</Badge> : null}
          {device.appVersion ? <Badge>v{device.appVersion}</Badge> : null}
          {categories.map(([category, on]) => (
            <Badge key={category} tone={on ? "leaf" : "neutral"}>
              {t(`admin.pushKit.category.${category}`)}
            </Badge>
          ))}
        </div>
        <small>
          {t("admin.pushKit.lastSeen")} · {japanStamp(device.lastSeenAt)}
        </small>
      </div>
      <div className="adm-actions">
        <Button
          size="sm"
          variant="ghost"
          icon={Send}
          busy={busy}
          disabled={!device.enabled}
          onClick={onTest}
        >
          {t("admin.pushKit.test")}
        </Button>
        <ConfirmButton
          size="sm"
          variant="ghost"
          icon={Trash2}
          confirmLabel={t("admin.pushKit.removeConfirm")}
          onConfirm={onRemove}
        >
          {t("admin.pushKit.remove")}
        </ConfirmButton>
      </div>
    </li>
  )
}

export function PushView(_: ViewProps) {
  const { t } = useAppSettings()
  const { api, act } = useAdmin()
  const resource = useResource(() => api.push(), [])
  const [busy, setBusy] = useState("")
  const [platform, setPlatform] = useState("")
  const [outcome, setOutcome] = useState<{
    ok: boolean
    queued?: boolean
    text: string
  } | null>(null)
  const state: AdminPushState | undefined = resource.data
  const enabledDevices = state?.devices.filter((item) => item.enabled) ?? []
  const devices = state?.devices ?? []
  const visibleDevices = platform
    ? devices.filter((device) => device.platform === platform)
    : devices

  const test = async (deviceId?: string) => {
    setBusy(deviceId || "all")
    const result = await act(() => api.testPush(deviceId))
    setBusy("")
    if (!result) return
    setOutcome({
      ok: result.ok,
      queued: result.queued,
      text: result.queued
        ? t("admin.pushKit.testQueuedDetail")
        : result.ok
          ? t("admin.pushKit.testSent", {
              count: result.devices,
              stale: result.stale,
            })
          : result.error || t("admin.pushKit.testFailed"),
    })
    void resource.reload()
  }

  const remove = async (deviceId: string) => {
    setBusy(deviceId)
    const done = await act(
      () => api.deletePushDevice(deviceId),
      "admin.notice.pushDeviceRemoved",
    )
    setBusy("")
    if (done !== undefined) void resource.reload()
  }

  return (
    <div className="adm-view">
      <PageHeader
        title={t("admin.pushKit.title")}
        actions={
          <Button
            icon={Send}
            variant="primary"
            busy={busy === "all"}
            disabled={!enabledDevices.length}
            onClick={() => void test()}
          >
            {t("admin.pushKit.testAll")}
          </Button>
        }
      />
      {!state ? (
        <Loading />
      ) : (
        <>
          <Panel icon={BellRing} title={t("admin.pushKit.service")}>
            <Facts
              items={[
                [
                  t("admin.pushKit.status"),
                  state.configured ? (
                    <Badge tone="leaf">{t("admin.pushKit.configured")}</Badge>
                  ) : (
                    <Badge tone="danger">
                      {t("admin.pushKit.unconfigured")}
                    </Badge>
                  ),
                ],
                [t("admin.pushKit.projectId"), state.projectId || "—"],
                [t("admin.pushKit.keyId"), state.keyId || "—"],
                [t("admin.pushKit.subAccount"), state.subAccount || "—"],
                [t("admin.pushKit.category"), state.category || "—"],
                [
                  t("admin.pushKit.testMode"),
                  state.testMode ? (
                    <Badge tone="honey">{t("admin.pushKit.on")}</Badge>
                  ) : (
                    t("admin.pushKit.off")
                  ),
                ],
              ]}
            />
          </Panel>
          <Panel
            icon={BellRing}
            title={t("admin.pushKit.devices", { count: visibleDevices.length })}
            actions={
              <FilterSelect
                label={t("admin.pushKit.deviceType")}
                value={platform}
                onChange={setPlatform}
                options={[
                  { value: "", label: t("admin.pushKit.allDeviceTypes") },
                  { value: "android", label: "Android" },
                  { value: "harmonyos", label: "HarmonyOS" },
                ]}
              />
            }
          >
            {outcome ? (
              <Callout
                tone={outcome.ok ? "leaf" : "danger"}
                title={
                  outcome.queued
                    ? t("admin.pushKit.testQueued")
                    : outcome.ok
                      ? t("admin.pushKit.testSucceeded")
                      : t("admin.pushKit.testFailed")
                }
              >
                {outcome.text}
              </Callout>
            ) : null}
            {visibleDevices.length ? (
              <ul className="adm-push-devices">
                {visibleDevices.map((device) => (
                  <DeviceRow
                    key={device.deviceId}
                    device={device}
                    busy={busy === device.deviceId}
                    onTest={() => void test(device.deviceId)}
                    onRemove={() => void remove(device.deviceId)}
                  />
                ))}
              </ul>
            ) : platform ? (
              <Empty
                icon={BellRing}
                title={t("admin.pushKit.noMatchingDevices")}
              />
            ) : (
              <Empty icon={BellRing} title={t("admin.pushKit.noDevices")}>
                {t("admin.pushKit.noDevicesHint")}
              </Empty>
            )}
          </Panel>
        </>
      )}
    </div>
  )
}
