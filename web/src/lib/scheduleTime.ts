// Scheduled publish times are kept as UTC ISO instants from hydration to the
// API request. Only the picker interprets them, always in the browser's local
// time zone, which is shown next to the picker.

export type ScheduleTimeUnit = 'hours' | 'minutes';

/** Normalizes an API timestamp to a UTC ISO instant, or '' when absent. */
export function toScheduleInstant(value?: string | null): string {
  return value ? new Date(value).toISOString() : '';
}

/** Moves the instant to a local calendar day, keeping its local time. */
export function withScheduleDate(instant: string, day: Date): string {
  const time = instant ? new Date(instant) : new Date();
  const next = new Date(day);
  next.setHours(time.getHours(), time.getMinutes(), 0, 0);
  return next.toISOString();
}

export function withScheduleTime(
  instant: string,
  unit: ScheduleTimeUnit,
  value: number,
): string {
  const next = new Date(instant);
  if (unit === 'hours') {
    next.setHours(value);
  } else {
    next.setMinutes(value);
  }
  return next.toISOString();
}

/** Two-digit local hour or minute of the instant. */
export function scheduleTimePart(
  instant: string,
  unit: ScheduleTimeUnit,
): string {
  const date = new Date(instant);
  const value = unit === 'hours' ? date.getHours() : date.getMinutes();
  return value.toString().padStart(2, '0');
}

/** Minutes ahead of UTC as `GMT+05:30`. */
function formatOffset(minutes: number): string {
  const pad = (value: number) => value.toString().padStart(2, '0');
  const ahead = Math.abs(minutes);
  return `GMT${minutes < 0 ? '-' : '+'}${pad(Math.floor(ahead / 60))}:${pad(ahead % 60)}`;
}

/** Local time zone and its offset at the instant, e.g. `Asia/Kolkata (GMT+05:30)`. */
export function scheduleTimeZoneLabel(instant: string): string {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const date = instant ? new Date(instant) : new Date();
  const offset = formatOffset(-date.getTimezoneOffset());
  return zone ? `${zone} (${offset})` : offset;
}
