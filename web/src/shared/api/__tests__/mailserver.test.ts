import { describe, expect, it } from 'vitest';
import {
  isReservedLocalpart,
  isTerminalOperationStatus,
  isValidLocalpart,
} from '../mailserver';

describe('mailserver Rev 2 contract localpart validation', () => {
  it('accepts valid 1-char, 2-char, 64-char, and punctuation-safe localparts', () => {
    const valid = ['a', 'hi', 'a.b', 'a_b', 'a-b', 'x9', 'a'.repeat(64)];
    for (const v of valid) {
      expect(isValidLocalpart(v), `expected ${JSON.stringify(v)} to be valid`).toBe(true);
    }
  });

  it('rejects invalid formats, consecutive dots, uppercase, unicode, spaces, and trailing newlines', () => {
    const invalid = [
      '',
      'a'.repeat(65),
      'a..b',
      '.ab',
      'ab.',
      '-ab',
      'ab_',
      'a+b',
      'A',
      '中文',
      ' hi',
      'hi ',
      'hi\n',
    ];
    for (const v of invalid) {
      expect(isValidLocalpart(v), `expected ${JSON.stringify(v)} to be invalid`).toBe(false);
    }
  });

  it('enforces startsWith reserved prefix matching for built-in and custom lists', () => {
    const reserved = ['admin', 'abuse', 'noreply', 'no-reply', 'team'];
    expect(isReservedLocalpart('admin', reserved)).toBe(true);
    expect(isReservedLocalpart('admin-team', reserved)).toBe(true);
    expect(isReservedLocalpart('abuse2', reserved)).toBe(true);
    expect(isReservedLocalpart('noreply', reserved)).toBe(true);
    expect(isReservedLocalpart('no-reply', reserved)).toBe(true);
    expect(isReservedLocalpart('team1', reserved)).toBe(true);
    expect(isReservedLocalpart('alice', reserved)).toBe(false);
  });

  it('identifies terminal operation states accurately', () => {
    expect(isTerminalOperationStatus('pending')).toBe(false);
    expect(isTerminalOperationStatus('running')).toBe(false);
    expect(isTerminalOperationStatus('retrying')).toBe(false);
    expect(isTerminalOperationStatus('succeeded')).toBe(true);
    expect(isTerminalOperationStatus('failed')).toBe(true);
    expect(isTerminalOperationStatus('superseded')).toBe(true);
  });
});
