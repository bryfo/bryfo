import { describe, expect, it } from 'vitest';
import { classifyNavigation, isAllowedExternalUrl } from '../main/navigationGuard';

describe('navigationGuard', () => {
  it('allows same-origin workspace navigations', () => {
    expect(classifyNavigation('https://mail.example.com/mail?thread=1', 'https://mail.example.com')).toEqual({
      action: 'allow',
    });
  });

  it('routes cross-origin links and mailto URIs to the OS browser', () => {
    expect(classifyNavigation('https://stripe.com/pay/cs_123', 'https://mail.example.com')).toEqual({
      action: 'open_external',
      url: 'https://stripe.com/pay/cs_123',
    });
    expect(classifyNavigation('mailto:user@example.com', 'https://mail.example.com')).toEqual({
      action: 'open_external',
      url: 'mailto:user@example.com',
    });
  });

  it('blocks dangerous protocols outright', () => {
    expect(classifyNavigation('javascript:alert(1)', 'https://mail.example.com').action).toBe('block');
    expect(classifyNavigation('file:///etc/passwd', 'https://mail.example.com').action).toBe('block');
    expect(classifyNavigation('data:text/html,<h1>x</h1>', 'https://mail.example.com').action).toBe('block');
    expect(isAllowedExternalUrl('file:///etc/passwd')).toBe(false);
    expect(isAllowedExternalUrl('https://example.com')).toBe(true);
  });

  it('rejects protocol-relative URLs and keeps malformed URLs blocked', () => {
    expect(classifyNavigation('//evil.example/path', 'https://mail.example.com').action).toBe('block');
    expect(classifyNavigation('ftp://files.example.com/a', 'https://mail.example.com').action).toBe('block');
    expect(classifyNavigation('not-a-url', 'https://mail.example.com').action).toBe('block');
  });
});
