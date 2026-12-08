import type {
  WorksCoverStatus,
  WorksMergeConflict,
  WorksRecentReport,
} from "@/admin/types"
import type { WorksSettings } from "@/admin/visibility-types"

/** The Works endpoints of the console's client (use-admin-data.ts). */
export function worksEndpoints(
  get: <T>(path: string) => Promise<T>,
  send: <T>(method: string, path: string, body?: unknown) => Promise<T>,
) {
  return {
    worksCovers: () => get<WorksCoverStatus>("/media/works-covers"),
    worksConflicts: () =>
      get<{ items: WorksMergeConflict[] }>("/videos/works-conflicts"),
    worksRecent: () => get<WorksRecentReport>("/videos/works-recent"),
    worksSettings: () => get<WorksSettings>("/works/settings"),
    updateWorksSettings: (settings: WorksSettings) =>
      send<WorksSettings>("PUT", "/works/settings", settings),
  }
}
