const COCOA = "#4b1f0e"

/**
 * The paper crown of a Japanese kindergarten's birthday party, askew over a
 * head 100 units wide. `bold` thickens it for the header's small portrait.
 */
export function CrownDrawing({ bold = false }: { bold?: boolean }) {
  const bobble = bold ? 6 : 4.6
  return (
    <g
      transform="rotate(-7 50 0)"
      stroke={COCOA}
      strokeLinejoin="round"
      strokeWidth={bold ? 5 : 3.4}
    >
      <path
        d="M20 9 15 -21 33 -9 50 -31 67 -9 85 -21 80 9Q50 0 20 9Z"
        fill="#f6c65b"
      />
      <path
        d="M19 3Q50 -6 81 3L80 9Q50 0 20 9Z"
        fill="#e3173f"
        strokeWidth={bold ? 3 : 2.4}
      />
      <g fill="#fffaf2" strokeWidth={bold ? 4 : 2.6}>
        <circle cx="15" cy="-22" r={bobble} />
        <circle cx="50" cy="-33" r={bobble} />
        <circle cx="85" cy="-22" r={bobble} />
      </g>
    </g>
  )
}

/** The crown the header's portrait wears on Kano's birthday. */
export function BirthdayCrown() {
  return (
    <svg
      className="site-brand-crown"
      viewBox="4 -46 92 62"
      aria-hidden="true"
      focusable="false"
    >
      <CrownDrawing bold />
    </svg>
  )
}
