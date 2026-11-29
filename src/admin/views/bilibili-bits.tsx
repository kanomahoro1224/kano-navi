import { KeyRound } from "lucide-react"

import { useAppSettings } from "@/app-settings"
import type { BilibiliLogin, Sources } from "@/admin/types"
import { Badge, type Tone } from "@/admin/ui"
import { formatRelative, japanStamp } from "@/admin/format"
import { explainCode } from "@/admin/views/run-parts"

/** A Japan time with how long ago or until it is, or null. */
export function useStamp() {
  const { locale } = useAppSettings()
  return (value: string | null | undefined) =>
    value ? `${japanStamp(value)} · ${formatRelative(value, locale)}` : null
}

/** An error code explained, with the code as its tooltip, or nothing. */
export function ErrorText({ code }: { code: string | null | undefined }) {
  const { t } = useAppSettings()
  return code ? <span title={code}>{explainCode(code, t) ?? code}</span> : null
}

const loginStates: Record<BilibiliLogin, { key: string; tone: Tone }> = {
  signed_in: { key: "admin.bilibili.signedIn", tone: "leaf" },
  expired: { key: "admin.bilibili.loginExpired", tone: "danger" },
  unchecked: { key: "admin.bilibili.loginUnchecked", tone: "honey" },
  not_configured: { key: "admin.bilibili.anonymous", tone: "neutral" },
}

/** The login a Bilibili source sends: stored, expired or anonymous. */
export function loginOf(
  status: Sources["bilibili"] | undefined,
): BilibiliLogin {
  return status?.login ?? (status?.signedIn ? "signed_in" : "not_configured")
}

/** The login as a chip, without the panel's refresh wording. */
export function LoginBadge({ login }: { login: BilibiliLogin }) {
  const { t } = useAppSettings()
  const state = loginStates[login] ?? loginStates.not_configured
  return (
    <Badge tone={state.tone} icon={KeyRound}>
      {t(state.key)}
    </Badge>
  )
}
