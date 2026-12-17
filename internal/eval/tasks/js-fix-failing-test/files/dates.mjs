/** The calendar day of `date` in UTC, as YYYY-MM-DD. */
export function formatDay(date) {
  return `${date.getFullYear()}-${date.getMonth()}-${date.getDate()}`;
}
