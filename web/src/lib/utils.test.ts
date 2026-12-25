import { describe, expect, it } from 'vitest';
import { errorMessage, safeReturnPath, sanitizeUrl } from './utils';

describe('safeReturnPath', () => {
  it('keeps in-app paths', () => {
    expect(safeReturnPath('/connect/abc?x=1')).toBe('/connect/abc?x=1');
  });

  it('falls back to the dashboard for anything that could leave the app', () => {
    for (const next of [
      null,
      '',
      'https://evil.example.com',
      '//evil.example.com',
      '/\\evil.example.com',
      'javascript:alert(1)',
      '/connect\n/abc',
    ]) {
      expect(safeReturnPath(next)).toBe('/');
    }
  });
});

describe('sanitizeUrl', () => {
  it('allows safe absolute schemes', () => {
    expect(sanitizeUrl('https://example.com/x')).toBe('https://example.com/x');
    expect(sanitizeUrl('http://example.com')).toBe('http://example.com/');
    expect(sanitizeUrl('mailto:a@b.com')).toBe('mailto:a@b.com');
    expect(sanitizeUrl('tel:+15551234')).toBe('tel:+15551234');
  });

  it('allows relative references and anchors', () => {
    expect(sanitizeUrl('/posts/1')).toBe('/posts/1');
    expect(sanitizeUrl('#section')).toBe('#section');
    expect(sanitizeUrl('./rel')).toBe('./rel');
    expect(sanitizeUrl('?q=1')).toBe('?q=1');
  });

  it('rejects dangerous schemes, including obfuscated ones', () => {
    expect(sanitizeUrl('javascript:alert(1)')).toBeNull();
    expect(sanitizeUrl('  javascript:alert(1)')).toBeNull();
    expect(sanitizeUrl('java\tscript:alert(1)')).toBeNull();
    expect(sanitizeUrl('JavaScript:alert(1)')).toBeNull();
    expect(sanitizeUrl('data:text/html,<script>1</script>')).toBeNull();
    expect(sanitizeUrl('vbscript:msgbox(1)')).toBeNull();
  });

  it('returns null for empty input', () => {
    expect(sanitizeUrl('')).toBeNull();
    expect(sanitizeUrl('   ')).toBeNull();
  });
});

describe('errorMessage', () => {
  const apiError = (code: string, message: string) =>
    Object.assign(new Error(message), { status: 400, code });

  it('words stable API error codes from the errors catalog', () => {
    expect(errorMessage(apiError('rate_limited', 'slow down'), 'x')).toBe(
      'Too many requests. Try again later.',
    );
  });

  it('keeps the server message for codes the catalog does not word', () => {
    expect(
      errorMessage(apiError('validation_error', 'Title is required'), 'x'),
    ).toBe('Title is required');
  });

  it('explains network failures and falls back for non-errors', () => {
    expect(errorMessage(new TypeError('Failed to fetch'), 'x')).toBe(
      "Can't reach the server. Check your connection and try again.",
    );
    expect(errorMessage('boom', 'Something went wrong')).toBe(
      'Something went wrong',
    );
  });
});
