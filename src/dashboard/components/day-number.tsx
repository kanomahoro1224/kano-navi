/** A day's date in the week, in its weekend colour; weekday 0 is Monday. */
export function DayNumber({ day, weekday }: { day: Date; weekday: number }) {
  return (
    <span
      className={`guide-day-number${weekday === 5 ? " is-saturday" : ""}${weekday === 6 ? " is-sunday" : ""}`}
      aria-hidden="true"
    >
      {day.getDate()}
    </span>
  )
}
