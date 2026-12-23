import { useAppSettings } from "@/app-settings"
import { isBirthday } from "@/lib/birthday"
import { BirthdayMark } from "@/site/birthday-mark"
import { localDateKey } from "../format"

/**
 * A day's date in the week, in its weekend colour; weekday 0 is Monday.
 * Kano's birthday carries its slice of cake.
 */
export function DayNumber({ day, weekday }: { day: Date; weekday: number }) {
  const { t } = useAppSettings()
  return (
    <>
      <span
        className={`guide-day-number${weekday === 5 ? " is-saturday" : ""}${weekday === 6 ? " is-sunday" : ""}`}
        aria-hidden="true"
      >
        {day.getDate()}
      </span>
      {isBirthday(localDateKey(day)) ? (
        <BirthdayMark label={t("birthday.day")} />
      ) : null}
    </>
  )
}
