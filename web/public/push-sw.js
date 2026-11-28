function resolveSafeSameOriginUrl(rawTarget) {
  const fallbackUrl = new URL('/mail', self.location.origin).href;
  try {
    const parsed = new URL(String(rawTarget || '/mail'), self.location.origin);
    if (
      parsed.origin === self.location.origin &&
      (parsed.protocol === 'https:' || parsed.protocol === 'http:')
    ) {
      return parsed.href;
    }
  } catch {
    // Fall back to /mail on malformed URLs
  }
  return fallbackUrl;
}

function parseSameOriginClientUrl(rawUrl) {
  try {
    const parsed = new URL(String(rawUrl || ''));
    if (parsed.origin === self.location.origin) {
      return parsed;
    }
  } catch {
    // Ignore non-parseable client URLs (e.g. about:blank)
  }
  return null;
}

self.addEventListener('push', (event) => {
  const isZh =
    typeof navigator !== 'undefined' &&
    typeof navigator.language === 'string' &&
    navigator.language.toLowerCase().startsWith('zh');

  const defaultTitle = isZh ? 'Bryfo 新通知' : 'New Bryfo Notification';
  const defaultBody = isZh ? '你有一条新的邮件动态' : 'You have a new mail update';

  let data = {
    title: '',
    title_en: '',
    body: '',
    body_en: '',
    url: '',
    tag: 'bryfo-default',
    thread_id: '',
  };

  if (event.data) {
    try {
      const parsed = event.data.json();
      if (parsed && typeof parsed === 'object') {
        data = { ...data, ...parsed };
      }
    } catch {
      data.body = event.data.text();
    }
  }

  const effectiveTitle = !isZh
    ? data.title_en || data.title || defaultTitle
    : data.title || data.title_en || defaultTitle;
  const effectiveBody = !isZh
    ? data.body_en || data.body || defaultBody
    : data.body || data.body_en || defaultBody;

  // Derive deep-link URL from thread_id or tag when server omits explicit url
  let targetUrl = data.url || '';
  if (!targetUrl || targetUrl === '/') {
    if (data.thread_id) {
      targetUrl = `/mail?thread=${encodeURIComponent(data.thread_id)}`;
    } else if (typeof data.tag === 'string') {
      if (data.tag.startsWith('snooze-')) {
        const tid = data.tag.slice('snooze-'.length);
        if (tid) targetUrl = `/mail?thread=${encodeURIComponent(tid)}`;
      } else if (data.tag.startsWith('thread-')) {
        const tid = data.tag.slice('thread-'.length);
        if (tid) targetUrl = `/mail?thread=${encodeURIComponent(tid)}`;
      } else if (data.tag === 'mcp-approval') {
        targetUrl = '/mail?mcp_approval=1';
      }
    }
  }
  const safeTargetUrl = resolveSafeSameOriginUrl(targetUrl || '/mail');

  event.waitUntil(
    self.registration.showNotification(effectiveTitle, {
      body: effectiveBody,
      tag: data.tag || 'bryfo-mail',
      icon: '/icon.svg',
      badge: '/icon.svg',
      data: { url: safeTargetUrl, threadId: data.thread_id || null },
    }),
  );
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const notifData = event.notification.data || {};
  const targetUrl = resolveSafeSameOriginUrl(notifData.url || '/mail');
  const threadId = notifData.threadId || null;

  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(async (clients) => {
      const sameOriginClients = [];
      let preferredClient = null;
      for (const c of clients) {
        const parsed = parseSameOriginClientUrl(c.url);
        if (!parsed) continue;
        sameOriginClients.push(c);
        if (!preferredClient) {
          const p = parsed.pathname;
          if (p === '/mail' || p.startsWith('/mail/') || p === '/' || p.startsWith('/threads/')) {
            preferredClient = c;
          }
        }
      }
      const clientToUse = preferredClient || sameOriginClients[0];

      if (clientToUse) {
        try {
          clientToUse.postMessage({ type: 'OPEN_THREAD', threadId, url: targetUrl });
        } catch {
          // Ignore postMessage errors on transient client states
        }
        if ('focus' in clientToUse) {
          return clientToUse.focus();
        }
        return;
      }

      if (self.clients.openWindow) {
        return self.clients.openWindow(targetUrl);
      }
    }),
  );
});
