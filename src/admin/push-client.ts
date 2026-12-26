import type { AdminPushState, AdminWebPushState } from "@/admin/types"

type PushClientDeps = {
  get: <T>(path: string) => Promise<T>
  send: <T>(method: string, path: string, body?: unknown) => Promise<T>
  sendSlow: <T>(method: string, path: string, body?: unknown) => Promise<T>
  enc: (value: string) => string
}

/**
 * Push delivery, for the App's devices and the browsers' subscriptions. The
 * console's transport is passed in, so these calls share its read and write
 * keys without owning it.
 */
export function pushClient({ get, send, sendSlow, enc }: PushClientDeps) {
  return {
    push: () => get<AdminPushState>("/push"),
    /** Sends the test notification to one device, or to every enabled one. */
    testPush: (deviceId?: string) =>
      sendSlow<{
        ok: boolean
        devices: number
        stale: number
        error: string
        queued?: boolean
      }>("POST", "/push/test", deviceId ? { deviceId } : {}),
    deletePushDevice: (deviceId: string) =>
      send<null>("DELETE", `/push/devices/${enc(deviceId)}`),
    /** The browser view: subscriptions and the test-mode switch. */
    webPush: () => get<AdminWebPushState>("/push/web"),
    updateWebPushSettings: (body: { testMode: boolean }) =>
      send<AdminWebPushState>("PUT", "/push/web", body),
    /** Sends the sample notification to every subscribed browser, or one. */
    testWebPush: (endpoint?: string) =>
      sendSlow<{
        ok: boolean
        subscriptions: number
        stale: number
        testMode: boolean
        error: string
      }>(
        "POST",
        "/push/test",
        endpoint ? { transport: "web", endpoint } : { transport: "web" },
      ),
    deleteWebPush: (endpoint: string) =>
      send<null>("DELETE", `/push/web?endpoint=${enc(endpoint)}`),
  }
}
