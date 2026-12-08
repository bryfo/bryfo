import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, apiRequest } from '@/lib/api/client';
import {
  cn,
  formatBytes,
  formatFullTime,
  formatRelativeTime,
  initialsOf,
  splitAddresses,
} from '@/lib/utils';

describe('utils', () => {
  describe('cn', () => {
    it('merges conditional and conflicting tailwind classes', () => {
      const hidden = false;
      expect(cn('px-2 py-1', hidden && 'hidden', 'px-4', undefined, null)).toBe('py-1 px-4');
    });
  });

  describe('formatRelativeTime', () => {
    beforeEach(() => {
      vi.useFakeTimers();
      // Fixed local time: 2026-06-15 14:30:00
      vi.setSystemTime(new Date(2026, 5, 15, 14, 30, 0));
    });

    afterEach(() => {
      vi.useRealTimers();
    });

    it('returns empty string for invalid date input', () => {
      expect(formatRelativeTime('not-a-date')).toBe('');
      expect(formatRelativeTime('')).toBe('');
    });

    it('returns Just now by default (en) and 刚刚 for zh-CN within 60 seconds', () => {
      const thirtySecondsAgo = new Date(2026, 5, 15, 14, 29, 30).toISOString();
      expect(formatRelativeTime(thirtySecondsAgo)).toBe('Just now');
      expect(formatRelativeTime(thirtySecondsAgo, 'zh-CN')).toBe('刚刚');
    });

    it('returns HH:MM for earlier timestamps on the same day', () => {
      const morning = new Date(2026, 5, 15, 9, 5, 0).toISOString();
      expect(formatRelativeTime(morning)).toBe('09:05');
      expect(formatRelativeTime(morning, 'zh-CN')).toBe('09:05');
    });

    it('returns Yesterday by default (en) and 昨天 for zh-CN timestamps', () => {
      const yesterday = new Date(2026, 5, 14, 18, 0, 0).toISOString();
      expect(formatRelativeTime(yesterday)).toBe('Yesterday');
      expect(formatRelativeTime(yesterday, 'zh-CN')).toBe('昨天');
    });

    it('returns short month/day by default (en) and M月D日 for zh-CN in the same year', () => {
      const march = new Date(2026, 2, 8, 12, 0, 0).toISOString();
      expect(formatRelativeTime(march)).toBe('Mar 8');
      expect(formatRelativeTime(march, 'zh-CN')).toBe('3月8日');
    });

    it('returns formatted year/date by default (en) and YYYY/M/D for zh-CN in previous years', () => {
      const lastYear = new Date(2025, 11, 25, 10, 0, 0).toISOString();
      expect(formatRelativeTime(lastYear)).toBe('Dec 25, 2025');
      expect(formatRelativeTime(lastYear, 'zh-CN')).toBe('2025/12/25');
    });
  });

  describe('formatFullTime', () => {
    it('returns empty string for invalid ISO strings and formats valid ones', () => {
      expect(formatFullTime('invalid')).toBe('');
      const formatted = formatFullTime(new Date(2026, 0, 9, 8, 7, 0).toISOString());
      expect(formatted).toContain('2026');
      expect(formatted).toContain('08:07');
    });
  });

  describe('formatBytes', () => {
    it('formats bytes, kilobytes, and megabytes cleanly', () => {
      expect(formatBytes(0)).toBe('0 B');
      expect(formatBytes(512)).toBe('512 B');
      expect(formatBytes(1024)).toBe('1.0 KB');
      expect(formatBytes(1536)).toBe('1.5 KB');
      expect(formatBytes(2.5 * 1024 * 1024)).toBe('2.5 MB');
    });
  });

  describe('initialsOf', () => {
    it('derives initials from multi-word names, single names, emails, or fallback', () => {
      expect(initialsOf('Alice Bob', 'alice@example.com')).toBe('AB');
      expect(initialsOf('alice', 'alice@example.com')).toBe('AL');
      expect(initialsOf('', 'dev@example.com')).toBe('DE');
      expect(initialsOf('', '')).toBe('?');
      expect(initialsOf('张三', 'zhangsan@example.com')).toBe('张三');
      expect(initialsOf('林知远 (Jordan Lin)', 'jordan@example.com')).toBe('林知');
      expect(initialsOf('Infrastructure & Platform Group (APAC)', 'ops@example.com')).toBe('IP');
    });
  });

  describe('splitAddresses', () => {
    it('splits English/Chinese delimiters and filters non-email tokens', () => {
      const raw = 'alice@example.com, bob@corp.io; carol@test.org，dave@mail.cn；invalid-token  eve@a.b ';
      expect(splitAddresses(raw)).toEqual([
        'alice@example.com',
        'bob@corp.io',
        'carol@test.org',
        'dave@mail.cn',
        'eve@a.b',
      ]);
      expect(splitAddresses('   , ; ')).toEqual([]);
    });
  });
});

describe('ApiError & apiRequest', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it('constructs ApiError with status and message', () => {
    const err = new ApiError(403, 'forbidden');
    expect(err).toBeInstanceOf(Error);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(403);
    expect(err.message).toBe('forbidden');
  });

  it('resolves 200 JSON responses with default Content-Type and credentials', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ ok: true, count: 3 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const data = await apiRequest<{ ok: boolean; count: number }>('/threads?limit=10');
    expect(data).toEqual({ ok: true, count: 3 });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/v1/threads?limit=10');
    expect(init?.credentials).toBe('include');
    expect(init?.headers).toEqual(
      expect.objectContaining({
        'Content-Type': 'application/json',
        'Accept-Language': expect.stringMatching(/^(zh-CN|en)$/),
      }),
    );
  });

  it('throws ApiError with server error message for non-2xx JSON responses', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: 'invalid credentials' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    let caught: unknown;
    try {
      await apiRequest('/auth/login', {
        method: 'POST',
        body: JSON.stringify({ email: 'a@b.com', password: 'wrong' }),
      });
    } catch (err) {
      caught = err;
    }

    expect(caught).toBeInstanceOf(ApiError);
    expect((caught as ApiError).status).toBe(401);
    expect((caught as ApiError).message).toBe('invalid credentials');
  });

  it('falls back to HTTP status message for non-JSON error responses', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('<html>502 Bad Gateway</html>', {
        status: 502,
        headers: { 'Content-Type': 'text/html' },
      }),
    );

    await expect(apiRequest('/auth/me')).rejects.toMatchObject({
      status: 502,
      message: 'HTTP 502',
    });
  });

  it('falls back to HTTP status when JSON error body lacks error field', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ detail: 'oops' }), {
        status: 429,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await expect(apiRequest('/messages/send', { method: 'POST' })).rejects.toMatchObject({
      status: 429,
      message: 'HTTP 429',
    });
  });

  it('omits Content-Type header when sending FormData', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          attachment: {
            id: 'blob-1',
            filename: 'note.txt',
            content_type: 'text/plain',
            size_bytes: 5,
          },
        }),
        { status: 201, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const fd = new FormData();
    fd.append('file', new Blob(['hello'], { type: 'text/plain' }), 'note.txt');

    const res = await apiRequest<{ attachment: { id: string } }>('/attachments', {
      method: 'POST',
      body: fd,
    });
    expect(res.attachment.id).toBe('blob-1');

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/v1/attachments');
    expect(init?.credentials).toBe('include');
    expect(init?.body).toBe(fd);
    const headers = (init?.headers ?? {}) as Record<string, string>;
    expect(headers['Content-Type']).toBeUndefined();
    expect(headers['content-type']).toBeUndefined();
  });

  it('uploadAttachment helper posts FormData without forcing JSON Content-Type', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          attachment: {
            id: 'att-99',
            filename: 'report.txt',
            content_type: 'text/plain',
            size_bytes: 4,
          },
        }),
        { status: 201, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const file = new File(['data'], 'report.txt', { type: 'text/plain' });
    const res = await api.uploadAttachment(file);
    expect(res.attachment.id).toBe('att-99');

    const [, init] = fetchMock.mock.calls[0];
    expect(init?.body).toBeInstanceOf(FormData);
    expect((init?.headers as Record<string, string>)['Content-Type']).toBeUndefined();
  });
});
