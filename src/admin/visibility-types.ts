/** Which posts the public pages show, beside decisions on single posts. */
export interface PostSettings {
  /** Show posts X no longer has; a post shown by hand shows either way. */
  showDeleted: boolean
}

/** Which uploads the Works page lists. */
export interface WorksSettings {
  /** List the uploads whose every video is deleted. */
  showDeleted: boolean
}
