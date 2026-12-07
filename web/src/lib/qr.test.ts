import { describe, expect, it } from 'vitest';
import { qrPath } from './qr';

describe('qrPath', () => {
  it('draws each run of dark modules once, inside a quiet zone', () => {
    const { size, d } = qrPath(['110', '000', '011'], 2);
    expect(size).toBe(7);
    expect(d).toBe('M2 2h2v1h-2zM3 4h2v1h-2z');
  });
  it('draws nothing for an empty code', () => {
    expect(qrPath([], 4)).toEqual({ size: 8, d: '' });
  });
});
