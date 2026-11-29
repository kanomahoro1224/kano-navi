// Push delivery and the collector's Bilibili login, as the console sees them.
// They live apart from admin/types.ts so that file stays within its shape
// budget; admin/types.ts re-exports them for the callers that import there.

export interface AdminPushDevice {
  deviceId: string
  /** Masked server-side; the console never receives a usable token. */
  token: string
  platform: string
  locale: string
  appVersion: string
  enabled: boolean
  notifyLive: boolean
  notifyVideo: boolean
  notifyPost: boolean
  createdAt: string
  updatedAt: string
  lastSeenAt: string
}

export interface AdminWebPushSubscription {
  /** The full endpoint, used only to remove the row. */
  endpoint: string
  /** Masked form shown in the list. */
  endpointLabel: string
  locale: string
  userAgent: string
  enabled: boolean
  notifyLive: boolean
  notifyVideo: boolean
  notifyPost: boolean
  failureCount: number
  createdAt: string
  lastSeenAt: string
}

export interface AdminWebPushState {
  configured: boolean
  total: number
  enabled: number
  /** Test messages travel as important, so Do Not Disturb can be checked. */
  testMode: boolean
  subscriptions: AdminWebPushSubscription[]
}

export interface AdminPushState {
  configured: boolean
  projectId: string
  keyId: string
  subAccount: string
  category: string
  testMode: boolean
  devices: AdminPushDevice[]
}

/** The collector's scan-login state. Available is false when it is not running. */
export interface AdminBiliLoginStatus {
  available: boolean
  loggedIn: boolean
}

/** One issued code, already encoded as a data URL the console can render. */
export interface AdminBiliLoginQR {
  key: string
  image: string
}

/** Bilibili's own numbers: 0 signed in, 86090 scanned, 86101 waiting, 86038 expired. */
export interface AdminBiliLoginPoll {
  code: number
  pending: boolean
  /** The phone has read the code and only the confirmation is missing. */
  scanned: boolean
  loggedIn: boolean
  message: string
}
