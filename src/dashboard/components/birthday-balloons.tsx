import { useRef, useState, type CSSProperties } from "react"

import { BirthdayMark } from "./birthday"

const TONES = ["berry", "leaf", "lavender", "honey", "sky"]
const BUNCH = 11
/** More taps than this many balloons at once let nothing new up. */
const MOST = BUNCH * 4

interface Balloon {
  id: number
  tone: string
  style: CSSProperties
}

const between = (from: number, to: number) => from + Math.random() * (to - from)

/** A bunch spread over the card's width, each balloon at its own pace. */
function bunch(firstId: number): Balloon[] {
  return Array.from({ length: BUNCH }, (_, index) => ({
    id: firstId + index,
    tone: TONES[(firstId + index) % TONES.length],
    style: {
      "--x": `${(((index + between(0.1, 0.9)) / BUNCH) * 100).toFixed(1)}%`,
      "--size": `${between(30, 46).toFixed(0)}px`,
      "--rise": `${between(3.4, 5).toFixed(2)}s`,
      "--wait": `${between(0, 1.1).toFixed(2)}s`,
      "--sway": `${between(-9, 9).toFixed(1)}deg`,
      // Where it hangs for readers who ask for less motion.
      "--rest": `${between(2, 30).toFixed(0)}%`,
    } as CSSProperties,
  }))
}

/**
 * The balloons X lets up over a profile on its birthday, here over the
 * profile card, and only when asked for.
 */
export function useBalloons() {
  const [balloons, setBalloons] = useState<Balloon[]>([])
  const nextId = useRef(0)

  const release = () => {
    const still = window.matchMedia?.(
      "(prefers-reduced-motion: reduce)",
    ).matches
    // Balloons that hang still leave when asked again.
    if (still && balloons.length) {
      setBalloons([])
      return
    }
    if (balloons.length + BUNCH > MOST) return
    const next = bunch(nextId.current)
    nextId.current += BUNCH
    setBalloons((current) => [...current, ...next])
  }

  const sky = balloons.length ? (
    <span className="balloons" aria-hidden="true">
      {balloons.map(({ id, tone, style }) => (
        <span
          key={id}
          className={`balloon is-${tone}`}
          style={style}
          onAnimationEnd={(event) => {
            // The swaying balloon inside it ends no flight.
            if (event.target !== event.currentTarget) return
            setBalloons((current) => current.filter((item) => item.id !== id))
          }}
        >
          <svg viewBox="0 0 40 92" focusable="false">
            <path
              className="balloon-string"
              d="M20 50Q15 60 20 70T20 91"
              fill="none"
              strokeLinecap="round"
              strokeWidth="1.6"
            />
            <path
              className="balloon-skin"
              d="M20 46.5C9 42 2 31 2 20.5A18 18.5 0 0 1 38 20.5C38 31 31 42 20 46.5ZM20 45.5L24 51.5H16Z"
            />
            <path
              className="balloon-shine"
              d="M8.5 19Q9 11 15.5 8"
              fill="none"
              strokeLinecap="round"
              strokeWidth="3.4"
            />
          </svg>
        </span>
      ))}
    </span>
  ) : null

  return { release, sky }
}

/**
 * The cake beside her name, which answers a pointer as her portrait does; the
 * portrait is the control the keyboard and screen readers reach.
 */
export function BirthdayCake({ release }: { release: () => void }) {
  return (
    <button
      type="button"
      className="birthday-cake"
      onClick={release}
      tabIndex={-1}
      aria-hidden="true"
    >
      <BirthdayMark />
    </button>
  )
}
