import { describe, expect, it } from 'vitest';
import {
  scheduleTimePart,
  scheduleTimeZoneLabel,
  toScheduleInstant,
  withScheduleDate,
  withScheduleTime,
} from './scheduleTime';

describe('scheduleTime', () => {
  it('keeps the server instant unchanged across hydration', () => {
    const serverValue = '2026-08-20T12:00:00Z';
    const hydrated = toScheduleInstant(serverValue);

    expect(hydrated).toBe('2026-08-20T12:00:00.000Z');
    expect(toScheduleInstant(hydrated)).toBe(hydrated);
    expect(toScheduleInstant('2026-08-20T17:30:00+05:30')).toBe(hydrated);
    expect(toScheduleInstant(null)).toBe('');
  });

  it('edits the local hour and minute without shifting the instant', () => {
    const instant = toScheduleInstant('2026-08-20T12:34:00Z');
    const local = new Date(instant);

    const sameHour = withScheduleTime(instant, 'hours', local.getHours());
    expect(sameHour).toBe(instant);

    const changedHour = new Date(withScheduleTime(instant, 'hours', 9));
    expect(changedHour.getHours()).toBe(9);
    expect(changedHour.getMinutes()).toBe(local.getMinutes());

    const changedMinute = new Date(withScheduleTime(instant, 'minutes', 5));
    expect(changedMinute.getMinutes()).toBe(5);
    expect(changedMinute.getHours()).toBe(local.getHours());
  });

  it('moves to another local day while keeping the local time', () => {
    const instant = toScheduleInstant('2026-08-20T12:34:00Z');
    const local = new Date(instant);
    const day = new Date(2026, 9, 3);

    const moved = new Date(withScheduleDate(instant, day));
    expect(moved.getFullYear()).toBe(2026);
    expect(moved.getMonth()).toBe(9);
    expect(moved.getDate()).toBe(3);
    expect(moved.getHours()).toBe(local.getHours());
    expect(moved.getMinutes()).toBe(local.getMinutes());
    expect(moved.getSeconds()).toBe(0);
  });

  it('reads two-digit local time parts', () => {
    const instant = toScheduleInstant('2026-08-20T12:04:00Z');
    const local = new Date(instant);

    expect(scheduleTimePart(instant, 'hours')).toBe(
      local.getHours().toString().padStart(2, '0'),
    );
    expect(scheduleTimePart(instant, 'minutes')).toBe(
      local.getMinutes().toString().padStart(2, '0'),
    );
  });

  it('labels the browser time zone with its offset', () => {
    expect(scheduleTimeZoneLabel('2026-08-20T12:00:00Z')).toMatch(/GMT/);
  });
});
