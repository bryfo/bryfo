package dev.bryfo.mobile.webview

import android.os.Handler
import android.os.Looper
import android.webkit.JavascriptInterface
import dev.bryfo.mobile.workspace.AppearanceState
import org.json.JSONObject
import java.util.Locale

/**
 * Exposes a minimal, hardened JavaScript bridge to the Bryfo WebView.
 * Zero filesystem, Keystore, SQLite, or desktop bootstrap secrets are exposed.
 */
class BryfoJsBridge(
    private val appVersion: String,
    private val isLocalWorkspaceProvider: () -> Boolean,
    private val onSetUnreadBadge: (Int) -> Unit,
    private val onNotify: (title: String, body: String, url: String?) -> Unit,
    private val onOpenExternal: (url: String) -> Unit,
    private val onStartOAuth: (kind: String, provider: String?, authUrl: String?, startPath: String?) -> Unit,
    private val onOpenSwitcher: () -> Unit,
    private val onOpenSettings: () -> Unit,
    private val onAppearanceChanged: (AppearanceState) -> Unit,
    private val onSaveBase64File: (filename: String, mimeType: String, base64Data: String) -> Unit,
    private val isOriginAllowed: () -> Boolean = { true },
    private val activeWorkspaceOriginProvider: () -> String? = { null },
) {
    private val mainHandler = Handler(Looper.getMainLooper())

    @JavascriptInterface
    fun getAppVersion(): String = appVersion

    @JavascriptInterface
    fun isLocalWorkspace(): Boolean = isLocalWorkspaceProvider()

    @JavascriptInterface
    fun setUnreadBadge(count: Int) {
        if (!isOriginAllowed()) return
        val safeCount = count.coerceIn(0, MAX_UNREAD_BADGE)
        runOnMain { onSetUnreadBadge(safeCount) }
    }

    @JavascriptInterface
    fun notify(title: String?, body: String?, url: String?) {
        if (!isOriginAllowed()) return
        val safeTitle = sanitizeText(title, MAX_NOTIFY_TITLE_LEN)
        val safeBody = sanitizeText(body, MAX_NOTIFY_BODY_LEN)
        if (safeTitle.isEmpty() && safeBody.isEmpty()) return

        val safeUrl = sanitizeNotificationUrl(url)
        runOnMain { onNotify(safeTitle, safeBody, safeUrl) }
    }

    @JavascriptInterface
    fun openExternal(url: String?): Boolean {
        if (!isOriginAllowed()) return false
        val trimmed = url?.trim().orEmpty()
        if (trimmed.isEmpty() || trimmed.length > MAX_URL_LEN) return false
        if (!NavigationGuard.isAllowedExternalUrl(trimmed)) return false
        runOnMain { onOpenExternal(trimmed) }
        return true
    }

    /**
     * Returns empty string on success, or a short error message on validation/dispatch failure.
     */
    @JavascriptInterface
    fun startDesktopOAuth(payloadJson: String?): String {
        if (!isOriginAllowed()) return "Origin not allowed"
        val raw = payloadJson ?: return "Missing OAuth payload"
        if (raw.length > MAX_JSON_PAYLOAD_LEN) return "OAuth payload too large"

        val obj = try {
            JSONObject(raw)
        } catch (_: Exception) {
            return "Invalid OAuth payload"
        }

        val kind = obj.optString("kind", "").trim().lowercase(Locale.ROOT)
        if (kind != "oidc" && kind != "mail") {
            return "Unsupported OAuth kind"
        }

        val provider = obj.optNullableString("provider", MAX_PROVIDER_LEN)
        val authUrl = obj.optNullableString("authUrl", MAX_URL_LEN)
        val startPath = obj.optNullableString("startPath", MAX_URL_LEN)

        if (kind == "mail") {
            if (authUrl.isNullOrBlank() || !NavigationGuard.isAllowedHttpUrl(authUrl)) {
                return "Invalid external OAuth URL"
            }
        } else if (startPath != null) {
            val wsOrigin = activeWorkspaceOriginProvider()
            if (wsOrigin != null) {
                try {
                    NavigationGuard.resolveSameOriginPath(wsOrigin, startPath)
                } catch (_: IllegalArgumentException) {
                    return "Invalid OAuth start path"
                }
            } else if (!startPath.startsWith("/") || startPath.startsWith("//") || startPath.startsWith("/\\")) {
                return "Invalid OAuth start path"
            }
        }

        runOnMain { onStartOAuth(kind, provider, authUrl, startPath) }
        return ""
    }

    @JavascriptInterface
    fun openDesktopSwitcher() {
        if (!isOriginAllowed()) return
        runOnMain { onOpenSwitcher() }
    }

    @JavascriptInterface
    fun openDesktopSettings() {
        if (!isOriginAllowed()) return
        runOnMain { onOpenSettings() }
    }

    @JavascriptInterface
    fun syncAppearance(payloadJson: String?) {
        if (!isOriginAllowed()) return
        val raw = payloadJson ?: return
        if (raw.length > MAX_JSON_PAYLOAD_LEN) return

        val obj = try {
            JSONObject(raw)
        } catch (_: Exception) {
            return
        }

        val skin = normalizeSkin(obj.optString("skin", "contrast"))
        val resolvedTheme = if (obj.optString("resolvedTheme", "light").trim().equals("dark", ignoreCase = true)) {
            "dark"
        } else {
            "light"
        }
        val lang = normalizeLang(obj.optString("lang", "en"))

        runOnMain {
            onAppearanceChanged(
                AppearanceState(
                    skin = skin,
                    resolvedTheme = resolvedTheme,
                    lang = lang,
                ),
            )
        }
    }

    @JavascriptInterface
    fun saveBase64File(filename: String?, mimeType: String?, base64Data: String?): Boolean {
        if (!isOriginAllowed()) return false
        val safeFilename = sanitizeFilename(filename)
        val safeMime = sanitizeMimeType(mimeType)
        val data = base64Data?.trim().orEmpty()
        if (data.isEmpty() || data.length > MAX_BASE64_PAYLOAD_CHARS) return false

        runOnMain { onSaveBase64File(safeFilename, safeMime, data) }
        return true
    }

    private fun sanitizeNotificationUrl(rawUrl: String?): String? {
        val candidate = rawUrl?.trim().orEmpty()
        if (candidate.isEmpty() || candidate.length > MAX_URL_LEN) return null
        if (candidate.any { it.code < 0x20 || it.code == 0x7F }) return null

        if (candidate.startsWith("/")) {
            val wsOrigin = activeWorkspaceOriginProvider() ?: return if (
                !candidate.startsWith("//") && !candidate.startsWith("/\\")
            ) {
                candidate
            } else {
                null
            }
            return try {
                NavigationGuard.resolveSameOriginPath(wsOrigin, candidate)
            } catch (_: IllegalArgumentException) {
                null
            }
        }

        return if (NavigationGuard.isAllowedExternalUrl(candidate)) candidate else null
    }

    private fun sanitizeText(raw: String?, maxLen: Int): String {
        if (raw.isNullOrEmpty()) return ""
        val cleaned = raw
            .replace(CONTROL_CHAR_REGEX, " ")
            .trim()
        return if (cleaned.length > maxLen) cleaned.substring(0, maxLen) else cleaned
    }

    private fun sanitizeFilename(raw: String?): String {
        val cleaned = raw.orEmpty()
            .replace(CONTROL_CHAR_REGEX, "")
            .replace('/', '_')
            .replace('\\', '_')
            .replace("..", "_")
            .trim()
        val fallback = if (cleaned.isEmpty()) "download" else cleaned
        return if (fallback.length > MAX_FILENAME_LEN) fallback.substring(0, MAX_FILENAME_LEN) else fallback
    }

    private fun sanitizeMimeType(raw: String?): String {
        val candidate = raw?.trim()?.lowercase(Locale.ROOT).orEmpty()
        if (candidate.isEmpty() || candidate.length > 128 || !MIME_REGEX.matches(candidate)) {
            return "application/octet-stream"
        }
        return candidate
    }

    private fun normalizeSkin(raw: String): String {
        val candidate = raw.trim().lowercase(Locale.ROOT)
        return if (candidate in VALID_SKINS) candidate else "contrast"
    }

    private fun normalizeLang(raw: String): String {
        return if (raw.trim().lowercase(Locale.ROOT).startsWith("zh")) "zh-CN" else "en"
    }

    private fun JSONObject.optNullableString(key: String, maxLen: Int): String? {
        if (!has(key) || isNull(key)) return null
        val value = optString(key, "").trim()
        if (value.isEmpty() || value.length > maxLen) return null
        if (value.any { it.code < 0x20 || it.code == 0x7F }) return null
        return value
    }

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }

    companion object {
        const val NATIVE_INTERFACE_NAME = "__BRYFO_ANDROID_NATIVE__"
        private const val MAX_UNREAD_BADGE = 999_999
        private const val MAX_NOTIFY_TITLE_LEN = 200
        private const val MAX_NOTIFY_BODY_LEN = 1000
        private const val MAX_URL_LEN = 4096
        private const val MAX_PROVIDER_LEN = 64
        private const val MAX_JSON_PAYLOAD_LEN = 8192
        private const val MAX_FILENAME_LEN = 255
        // ~50 MiB decoded binary payload in base64 (4/3 expansion + whitespace headroom).
        const val MAX_BASE64_PAYLOAD_CHARS = 70_000_000

        private val VALID_SKINS = setOf("contrast", "default", "glass", "mouve", "brutalism")
        private val CONTROL_CHAR_REGEX = Regex("[\\u0000-\\u001F\\u007F]")
        private val MIME_REGEX = Regex("^[a-z0-9!#\$&^_.+-]+/[a-z0-9!#\$&^_.+-]+$")

        /**
         * Idempotent injection script establishing `window.__BRYFO_DESKTOP__` and appearance sync.
         * Keeps registered `onOAuthDone` listeners intact across page lifecycle re-injections.
         */
        val BRIDGE_INJECTION_JS: String = """
(function() {
  var nativeBridge = window.__BRYFO_ANDROID_NATIVE__;
  if (!nativeBridge) return;

  var VALID_SKINS = {
    contrast: true,
    default: true,
    glass: true,
    mouve: true,
    brutalism: true
  };

  function normalizeSkin(raw) {
    var v = (raw || '').trim().toLowerCase();
    return VALID_SKINS[v] ? v : 'contrast';
  }

  function normalizeLang(raw) {
    var v = (raw || '').trim().toLowerCase();
    return v.indexOf('zh') === 0 ? 'zh-CN' : 'en';
  }

  function readCurrentAppearance() {
    var root = document.documentElement;
    var classList = root && root.classList;
    var dataTheme = root && root.getAttribute ? root.getAttribute('data-theme') : null;
    var resolvedTheme = 'light';
    if ((classList && classList.contains('dark')) || dataTheme === 'dark') {
      resolvedTheme = 'dark';
    } else if ((classList && classList.contains('light')) || dataTheme === 'light') {
      resolvedTheme = 'light';
    } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
      resolvedTheme = 'dark';
    }
    var skin = normalizeSkin(root && root.getAttribute ? root.getAttribute('data-skin') : null);
    var rawLang = (root && root.getAttribute ? root.getAttribute('lang') : null) ||
      (root && root.lang) ||
      navigator.language;
    var lang = normalizeLang(rawLang);
    return { skin: skin, resolvedTheme: resolvedTheme, lang: lang };
  }

  var listeners = window.__BRYFO_ANDROID_OAUTH_LISTENERS__;
  if (!listeners) {
    listeners = [];
    window.__BRYFO_ANDROID_OAUTH_LISTENERS__ = listeners;
  }

  if (typeof window.__BRYFO_ANDROID_OAUTH_DONE__ !== 'function') {
    window.__BRYFO_ANDROID_OAUTH_DONE__ = function(rawPayload) {
      var payload = rawPayload;
      if (typeof rawPayload === 'string') {
        try {
          payload = JSON.parse(rawPayload);
        } catch (e) {
          return;
        }
      }
      if (!payload || typeof payload !== 'object') return;
      var snapshot = listeners.slice();
      for (var i = 0; i < snapshot.length; i++) {
        try {
          snapshot[i](payload);
        } catch (e) {
          // ignore listener errors
        }
      }
    };
  }

  if (!window.__BRYFO_DESKTOP__) {
    var bridge = {
      platform: 'android',
      appVersion: String(nativeBridge.getAppVersion ? nativeBridge.getAppVersion() : '0.1.0'),
      get isLocalWorkspace() {
        return Boolean(nativeBridge.isLocalWorkspace ? nativeBridge.isLocalWorkspace() : false);
      },
      setUnreadBadge: function(count) {
        var safe = typeof count === 'number' && isFinite(count) && count > 0 ? Math.floor(count) : 0;
        nativeBridge.setUnreadBadge(safe);
      },
      notify: function(payload) {
        if (!payload || typeof payload !== 'object') return;
        nativeBridge.notify(
          payload.title != null ? String(payload.title) : '',
          payload.body != null ? String(payload.body) : '',
          payload.url != null ? String(payload.url) : null
        );
      },
      openExternal: function(url) {
        return new Promise(function(resolve, reject) {
          try {
            var ok = nativeBridge.openExternal(String(url || ''));
            if (ok) resolve();
            else reject(new Error('External URL blocked'));
          } catch (e) {
            reject(e);
          }
        });
      },
      startDesktopOAuth: function(payload) {
        return new Promise(function(resolve, reject) {
          try {
            var err = nativeBridge.startDesktopOAuth(JSON.stringify(payload || {}));
            if (!err) resolve();
            else reject(new Error(String(err)));
          } catch (e) {
            reject(e);
          }
        });
      },
      onOAuthDone: function(cb) {
        if (typeof cb !== 'function') return function() {};
        listeners.push(cb);
        return function() {
          var idx = listeners.indexOf(cb);
          if (idx >= 0) listeners.splice(idx, 1);
        };
      },
      openDesktopSwitcher: function() {
        nativeBridge.openDesktopSwitcher();
      },
      openDesktopSettings: function() {
        nativeBridge.openDesktopSettings();
      },
      syncAppearance: function(patch) {
        if (!patch || typeof patch !== 'object') return;
        nativeBridge.syncAppearance(JSON.stringify(patch));
      },
      saveBase64File: function(filename, mimeType, base64Data) {
        return Boolean(
          nativeBridge.saveBase64File(
            String(filename || 'download'),
            String(mimeType || 'application/octet-stream'),
            String(base64Data || '')
          )
        );
      }
    };

    try {
      Object.defineProperty(window, '__BRYFO_DESKTOP__', {
        value: bridge,
        writable: false,
        configurable: false,
        enumerable: false
      });
    } catch (e) {
      window.__BRYFO_DESKTOP__ = bridge;
    }
  }

  if (!window.__BRYFO_APPEARANCE_SYNC_ACTIVE__) {
    window.__BRYFO_APPEARANCE_SYNC_ACTIVE__ = true;
    var lastKey = '';
    var pushAppearance = function() {
      try {
        var next = readCurrentAppearance();
        var key = next.resolvedTheme + ':' + next.skin + ':' + next.lang;
        if (key === lastKey) return;
        lastKey = key;
        nativeBridge.syncAppearance(JSON.stringify(next));
      } catch (e) {
        // ignore detached document timing issues
      }
    };

    var attachObserver = function() {
      pushAppearance();
      if (!document.documentElement) return;
      var observer = new MutationObserver(pushAppearance);
      observer.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['class', 'data-skin', 'data-theme', 'lang']
      });
      if (window.matchMedia) {
        var mql = window.matchMedia('(prefers-color-scheme: dark)');
        if (mql && typeof mql.addEventListener === 'function') {
          mql.addEventListener('change', pushAppearance);
        }
      }
      window.addEventListener('load', pushAppearance, { once: true });
      window.setTimeout(pushAppearance, 180);
      window.setTimeout(pushAppearance, 800);
    };

    if (document.readyState === 'loading') {
      window.addEventListener('DOMContentLoaded', attachObserver, { once: true });
    } else {
      attachObserver();
    }
  }
})();
        """.trimIndent()
    }
}
