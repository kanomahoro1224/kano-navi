import type {
  FetchMethodId,
  FetchOptions,
  FetchSelection,
  FetchSource,
  ScheduleSource,
} from "@/admin/types"

/** What a Run now asks the server to start. */
export type StartRun =
  | { kind: "sync" | "scan" }
  /** The missing smaller image copies, within one step's budget. */
  | { kind: "variants" }
  /** A one-off step run: the picked steps once, nothing saved. */
  | { kind: "workflow"; steps: string[] }
  /** A manual fetch through one method; it never falls back to another. */
  | {
      kind: "fetch"
      source: FetchSource | "shop"
      method: FetchMethodId
      window: FetchSelection
      options?: FetchOptions
    }
  /** One related X account's timeline, read as its timer reads it. */
  | {
      kind: "fetch"
      source: "x_related"
      method: "timeline"
      window: { mode: "incremental"; account: string }
      options?: FetchOptions
    }

/** A run start, or a source's Run now: its fixed chain once. */
export type StartWork = StartRun | { kind: "source"; source: ScheduleSource }
