/** Kano's birthday, as the month and day of a "YYYY-MM-DD" key. */
const BIRTHDAY = "12-24"

/** Whether a "YYYY-MM-DD" Japan date is Kano's birthday. */
export function isBirthday(key: string) {
  return key.slice(5) === BIRTHDAY
}
