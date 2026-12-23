import { CrownDrawing } from "@/site/birthday-crown"

const COCOA = "#4b1f0e"
const RED = "#e3173f"
const CREAM = "#fffaf2"

const SASH = "M-11.5 75Q50 98.5 111.5 75L108 103.5Q50 127 -8 103.5Z"
const SASH_ENDS = "M-7 80 -14 102 3 101ZM107 80 114 102 97 101Z"

/**
 * What her portrait wears on her birthday: the paper crown of a Japanese
 * kindergarten party, a strawberry on its front, and the party sash that
 * reads "the star of the day". Drawn over the portrait's own 100 units, with
 * the portrait's rim around both.
 */
export function BirthdayWear() {
  return (
    <svg
      className="birthday-wear"
      viewBox="0 0 100 100"
      aria-hidden="true"
      focusable="false"
    >
      <g className="birthday-wear-rim" strokeLinejoin="round">
        <CrownDrawing />
        <path d={SASH_ENDS} />
        <path d={SASH} />
      </g>
      <CrownDrawing />
      <g
        transform="rotate(-7 50 0)"
        stroke={COCOA}
        strokeLinejoin="round"
        strokeWidth="2.4"
      >
        <path
          d="M42.4 -15.8Q42.4 -20.5 50 -20.5Q57.6 -20.5 57.6 -15.8Q56.6 -6.2 50 -2.5Q43.4 -6.2 42.4 -15.8Z"
          fill={RED}
        />
        <path
          d="M43.4 -19.5 50 -23.4 56.6 -19.5 50 -15.8Z"
          fill="#5da36b"
          stroke="none"
        />
      </g>
      <path
        d={SASH_ENDS}
        fill="#b80f30"
        stroke={COCOA}
        strokeLinejoin="round"
        strokeWidth="2.6"
      />
      <path
        d={SASH}
        fill={RED}
        stroke={COCOA}
        strokeLinejoin="round"
        strokeWidth="2.6"
      />
      <path
        d="M-6.5 81Q50 103.5 106.5 81L104 98.5Q50 121 -4 98.5Z"
        fill={CREAM}
      />
      <path
        id="birthday-sash-line"
        d="M-6 95.7Q50 118.3 106 95.7"
        fill="none"
      />
      <text lang="ja" fill={RED} textAnchor="middle">
        <textPath href="#birthday-sash-line" startOffset="50%">
          本日の主役
        </textPath>
      </text>
    </svg>
  )
}
