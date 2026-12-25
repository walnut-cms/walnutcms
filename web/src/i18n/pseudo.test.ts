import { describe, expect, it } from 'vitest';
import { pseudoize } from './pseudo';

describe('pseudoize', () => {
  it('leaves interpolations and markup as written', () => {
    const text = pseudoize(
      'Drop {{count}} or <browse>find</browse> <1>one</1>',
    );

    expect(text).toContain('{{count}}');
    expect(text).toContain('<browse>');
    expect(text).toContain('</browse>');
    expect(text).toContain('<1>');
    expect(text).not.toContain('Drop');
  });
});
