const COCOA = "#4b1f0e"
const CREAM = "#f7e4c9"
const SCARF = "#e3173f"
const SPONGE = "#f2c98a"
const LEAF = "#5da36b"

/** One bent leg of the gallop, drawn from its hip down to a cocoa hoof. */
function Leg({ x, y, className }: { x: number; y: number; className: string }) {
  return (
    <g className={`sleigh-leg ${className}`}>
      <path
        className="sleigh-ground"
        d={`M${x} ${y}v15`}
        fill="none"
        strokeLinecap="round"
        strokeWidth="8.4"
      />
      <path
        d={`M${x} ${y}v11`}
        fill="none"
        stroke={CREAM}
        strokeLinecap="round"
        strokeWidth="4.4"
      />
    </g>
  )
}

/** The candle's height over its foot, at 00:00 and once it has burnt down. */
const CANDLE = { x: 58, foot: 32, tall: 31, stub: 7 }

/**
 * The cake's one candle: it burns down with the Japan day, `left` being the
 * share of it still to come, and is out in the last minute.
 */
function Candle({ left }: { left: number }) {
  const { x, foot, tall, stub } = CANDLE
  const height = Number((stub + (tall - stub) * left).toFixed(1))
  const top = foot - height
  return (
    <g className="sleigh-candle">
      {/* The stripes count from the foot, so they burn away from the top. */}
      <svg
        x={x - 2.6}
        y={top}
        width="5.2"
        height={height}
        viewBox={`0 ${-height} 5.2 ${height}`}
      >
        <path d="M0 0V-40H5.2V0Z" fill="#fffaf2" />
        <path
          d="M-1-5 7-10M-1-12 7-17M-1-19 7-24M-1-26 7-31M-1-33 7-38"
          stroke={SCARF}
          strokeWidth="2.4"
        />
      </svg>
      <path
        d={`M${x - 2.6} ${foot}V${top}H${x + 2.6}V${foot}M${x} ${top}v-2.6`}
        fill="none"
        stroke={COCOA}
        strokeLinecap="round"
        strokeLinejoin="round"
        strokeWidth="1.8"
      />
      <g transform={`translate(${x} ${top - 2.4})`}>
        {left > 0.001 ? (
          <g className="sleigh-flame">
            <path
              d="M0 1.6Q-4.6 1-4.3-3.2Q-4-6.6 0-12Q4-6.6 4.3-3.2Q4.6 1 0 1.6Z"
              fill="#f59a23"
            />
            <path
              d="M0 1Q-2.4.4-2.2-2Q-2-4 0-6.8Q2-4 2.2-2Q2.4.4 0 1Z"
              fill="#ffe08a"
            />
          </g>
        ) : (
          <path
            className="sleigh-smoke"
            d="M0 -1.5Q-3 -4 0 -6.5T0 -12"
            fill="none"
            strokeLinecap="round"
            strokeWidth="1.8"
          />
        )}
      </g>
    </g>
  )
}

/**
 * The deer of `KanoSeal`, red scarf and all, drawing a sleigh that carries a
 * strawberry cake. It faces right, its hooves and runners on the bottom edge;
 * a tall candle stands above the box.
 */
export function BirthdaySleigh({ dayLeft }: { dayLeft: number }) {
  return (
    <svg
      className="sleigh"
      viewBox="0 0 208 92"
      aria-hidden="true"
      focusable="false"
    >
      {/* The reins, from the sleigh's prow to the collar. */}
      <path
        className="sleigh-reins"
        d="M84 60Q112 74 146 62"
        fill="none"
        stroke={SCARF}
        strokeLinecap="round"
        strokeWidth="2.4"
      />
      <g className="sleigh-car">
        <Candle left={dayLeft} />
        {/* The cake rides where Santa would sit. */}
        <g stroke={COCOA} strokeLinejoin="round" strokeWidth="2.6">
          <path d="M27 34H67V56H27Z" fill={SPONGE} />
          <path
            d="M25 35Q25 29 31 29H63Q69 29 69 35V38Q69 42 65.5 42T62 38.5Q58 45 54 39Q50 46 46 39.5Q42 45 38 39Q35 44 31.5 40.5Q25 44 25 38Z"
            fill="#fffaf2"
          />
          <path
            d="M39 27.5Q37 18 47 17.5Q57 18 55 27.5Q52.5 32 47 32Q41.5 32 39 27.5Z"
            fill={SCARF}
          />
          <path d="M41 18.5 47 14 53 18.5 47 21Z" fill={LEAF} />
        </g>
        <g fill="#ffe3b0">
          <circle cx="44" cy="25" r="1.1" />
          <circle cx="50" cy="25" r="1.1" />
          <circle cx="47" cy="28.5" r="1.1" />
        </g>
        <path
          d="M10 34Q4 34 5 40Q8 70 24 72H70Q86 71 90 54Q91 48 86 48.5Q80 50 76 50H30Q20 50 17 40Q15 34 10 34Z"
          fill={SCARF}
          stroke={COCOA}
          strokeLinejoin="round"
          strokeWidth="2.8"
        />
        <path
          d="M14.5 53Q19 63 28 63.5H68Q77 63 81.5 56"
          fill="none"
          stroke={CREAM}
          strokeLinecap="round"
          strokeWidth="2.6"
        />
        <g className="sleigh-ground" fill="none" strokeLinecap="round">
          <path d="M28 73V85M66 73V85" strokeWidth="4" />
          <path d="M10 87.5H82Q97 87 96 75" strokeWidth="5" />
        </g>
      </g>
      <g className="sleigh-deer">
        <Leg x={129} y={71} className="is-back" />
        <Leg x={157} y={71} className="is-front" />
        <Leg x={122} y={71} className="is-front" />
        <Leg x={150} y={71} className="is-back" />
        {/* Tail, body and the pale spots of a young deer. */}
        <path
          d="M115 57Q106 54 107 47Q115 46 120 53Z"
          fill={CREAM}
          stroke={COCOA}
          strokeLinejoin="round"
          strokeWidth="2.6"
        />
        <path
          d="M116 64Q115 50 131 49H156Q168 50 167 64Q166 77 151 77H132Q117 77 116 64Z"
          fill={CREAM}
          stroke={COCOA}
          strokeWidth="2.8"
        />
        <g fill="#dfb98d">
          <circle cx="126" cy="57" r="2.2" />
          <circle cx="133" cy="62" r="2.2" />
          <circle cx="135" cy="54.5" r="2" />
          <circle cx="142" cy="59" r="2" />
        </g>
        {/* The seal's face: antlers, ears, scarf, head. */}
        <g className="sleigh-head">
          <g
            fill="none"
            stroke={COCOA}
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            <path
              d="M163 25Q161 14 157.5 6M160.5 16 154.5 12.5M178 25Q180 14 183.5 6M180.5 16 186.5 12.5"
              strokeWidth="6.6"
            />
            <path
              d="M163 25Q161 14 157.5 6M160.5 16 154.5 12.5M178 25Q180 14 183.5 6M180.5 16 186.5 12.5"
              stroke={SPONGE}
              strokeWidth="2.6"
            />
          </g>
          <g fill={CREAM} stroke={COCOA} strokeWidth="2.6">
            <ellipse
              cx="149.5"
              cy="25"
              rx="10.5"
              ry="5.8"
              transform="rotate(24 149.5 25)"
            />
            <ellipse
              cx="191.5"
              cy="25"
              rx="10.5"
              ry="5.8"
              transform="rotate(-24 191.5 25)"
            />
          </g>
          <g
            fill={SCARF}
            stroke={COCOA}
            strokeLinejoin="round"
            strokeWidth="2.4"
          >
            <path
              className="sleigh-scarf"
              d="M156 58 140 45 136 52.5 143 54.5 133.5 57 137 64.5 156 63Z"
            />
            <path d="M154.5 55Q170 51 186.5 53.5L187 61Q185.5 66.5 180 66.5Q170 68.5 160 66.5Q155 65.5 154.5 61Z" />
          </g>
          <path
            d="M154 35Q154 27.5 161 27.5H180Q187 27.5 187 35V48Q187 52.5 183 54.5L170.5 62.5 158 54.5Q154 52.5 154 48Z"
            fill={CREAM}
            stroke={COCOA}
            strokeLinejoin="round"
            strokeWidth="2.8"
          />
          <g fill={COCOA}>
            <ellipse cx="162.5" cy="44" rx="2.3" ry="3.2" />
            <ellipse cx="178.5" cy="44" rx="2.3" ry="3.2" />
            <path d="M168 51.5H173L170.5 54.8Z" />
          </g>
          <g fill={SCARF} opacity="0.35">
            <circle cx="159.5" cy="49.5" r="2.4" />
            <circle cx="181.5" cy="49.5" r="2.4" />
          </g>
        </g>
      </g>
    </svg>
  )
}
