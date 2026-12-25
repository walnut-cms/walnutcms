import { describe, expect, it } from 'vitest';
import { formatDate, formatDateTime, formatDeviceName } from './format';

const CHROME_WINDOWS =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36';
const SAFARI_IPHONE =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1';
const EDGE_MAC =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36 Edg/150.0.0.0';
const FIREFOX_LINUX =
  'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0';

describe('formatDeviceName', () => {
  it.each([
    [CHROME_WINDOWS, 'Chrome 156 on Windows'],
    [SAFARI_IPHONE, 'Safari 18 on iPhone'],
    [EDGE_MAC, 'Edge 150 on macOS'],
    [FIREFOX_LINUX, 'Firefox 140 on Linux'],
  ])('reads %s', (userAgent, expected) => {
    expect(formatDeviceName(userAgent)).toBe(expected);
  });

  it('keeps a value that is not a user agent', () => {
    expect(formatDeviceName('Maya’s laptop')).toBe('Maya’s laptop');
  });

  it('names a missing device', () => {
    expect(formatDeviceName('')).toBe('Unknown device');
    expect(formatDeviceName(null)).toBe('Unknown device');
  });
});

describe('date formatting', () => {
  it('uses one unambiguous format', () => {
    const value = new Date(2026, 9, 3, 17, 43).toISOString();
    expect(formatDate(value)).toBe('3 Oct 2026');
    expect(formatDateTime(value)).toBe('3 Oct 2026, 17:43');
  });

  it('falls back instead of throwing on a missing or invalid value', () => {
    expect(formatDate(null)).toBe('—');
    expect(formatDateTime(undefined, 'Never')).toBe('Never');
    expect(formatDateTime('not a date')).toBe('—');
  });
});
