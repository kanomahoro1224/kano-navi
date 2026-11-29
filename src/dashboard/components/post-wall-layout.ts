import type { Post } from "@/types"
import { useLayoutEffect, useState } from "react"

import type { PostWallPacking } from "../post-rows"
import { packPostWall, postWallCandidates } from "../post-rows"

/**
 * The post wall's layout: the posts it lays out at its current column count
 * (see postWallCandidates) and, for two or more columns, their masonry
 * packing (see packPostWall); older posts stay on the posts page. Pass
 * setWall as the wall's ref; its cells carry `post-wall-cell`.
 */
export function usePostWallLayout(posts: Post[]) {
  const [wall, setWall] = useState<HTMLDivElement | null>(null)
  const columns = useWallColumns(wall)
  const candidates = posts.slice(0, postWallCandidates(posts.length, columns))
  const packing = useWallPacking(wall, columns, candidates)
  // A packing for another column count waits for the next one, so its
  // placements never add a column the wall does not have.
  return {
    setWall,
    candidates,
    packing: packing?.columns === columns ? packing : null,
  }
}

/**
 * The wall's column count, from its --post-wall-columns, which follows the
 * section's width and never the wall's placements.
 */
function useWallColumns(wall: HTMLDivElement | null) {
  const [columns, setColumns] = useState(3)
  useLayoutEffect(() => {
    if (!wall) return
    // A wall without its stylesheet keeps the last count, so it is not taken
    // for a phone's single column.
    const measure = () => {
      const count = Number.parseInt(
        getComputedStyle(wall).getPropertyValue("--post-wall-columns"),
        10,
      )
      if (count > 0) setColumns(count)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(wall)
    return () => observer.disconnect()
  }, [wall])
  return columns
}

/**
 * Packs a wall of two or more columns from its cells' measured heights, again
 * whenever one changes size; a single column, or a wall not yet measured,
 * keeps the plain grid. Posts that do not fit stay laid out out of sight, so
 * their heights are known when the wall changes.
 */
function useWallPacking(
  wall: HTMLDivElement | null,
  columns: number,
  posts: Post[],
): PostWallPacking | null {
  const [packing, setPacking] = useState<PostWallPacking | null>(null)
  const ids = posts.map((post) => post.id).join(" ")
  useLayoutEffect(() => {
    if (!wall || columns < 2) {
      setPacking(null)
      return
    }
    const cells = Array.from(wall.querySelectorAll(":scope > .post-wall-cell"))
    const measure = () => {
      const gap = Number.parseFloat(getComputedStyle(wall).columnGap) || 0
      const next = packPostWall(
        cells.map((cell) => cell.getBoundingClientRect().height),
        columns,
        gap,
      )
      setPacking((previous) =>
        previous && samePacking(previous, next) ? previous : next,
      )
    }
    measure()
    const observer = new ResizeObserver(measure)
    for (const cell of cells) observer.observe(cell)
    return () => observer.disconnect()
  }, [wall, columns, ids])
  return packing
}

function samePacking(a: PostWallPacking, b: PostWallPacking) {
  return (
    a.columns === b.columns &&
    a.height === b.height &&
    a.places.length === b.places.length &&
    a.places.every(
      (place, index) =>
        place.column === b.places[index].column &&
        place.top === b.places[index].top &&
        place.height === b.places[index].height,
    )
  )
}
