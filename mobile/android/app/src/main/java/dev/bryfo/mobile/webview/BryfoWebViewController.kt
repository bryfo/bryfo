package dev.bryfo.mobile.webview

import android.annotation.SuppressLint
import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.net.http.SslCertificate
import android.net.http.SslError
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.webkit.CookieManager
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.WebSettingsCompat
import androidx.webkit.WebViewFeature
import dev.bryfo.mobile.BuildConfig
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.workspace.AppearanceState
import dev.bryfo.mobile.workspace.CertPinTrust
import dev.bryfo.mobile.workspace.CertPromptRequest
import dev.bryfo.mobile.workspace.WorkspaceConfig
import dev.bryfo.mobile.workspace.WorkspaceKind
import dev.bryfo.mobile.workspace.WorkspaceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.resume

/**
 * Manages the hardened Android WebView lifecycle, workspace isolation, SSL TOFU pinning,
 * JS bridge injection, WebAuthn Passkeys support, local engine cookie bootstrap, and back navigation.
 */
class BryfoWebViewController(
    private val context: Context,
    private val store: WorkspaceStore,
    private val localEngine: LocalEngineHost,
    private val certPinTrust: CertPinTrust,
    private val oauthCoordinator: OAuthCoordinator,
    private val fileTransfer: FileTransferHelper,
    private val onAppearanceChanged: (AppearanceState) -> Unit,
    private val onOpenSwitcher: () -> Unit,
    private val onOpenSettings: () -> Unit,
    private val onCertPrompt: (CertPromptRequest) -> Unit,
    private val onNotification: (title: String, body: String, url: String?) -> Unit,
    private val onLoadingChanged: (Boolean) -> Unit = {},
    private val onLoadError: (String?) -> Unit = {},
) {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    private var webView: WebView? = null
    private var loadJob: Job? = null

    @Volatile
    private var activeWorkspace: WorkspaceConfig? = null

    @Volatile
    private var currentPageOriginAllowed: Boolean = false

    @Volatile
    private var destroyed: Boolean = false

    private val jsBridge = BryfoJsBridge(
        appVersion = BuildConfig.VERSION_NAME,
        isLocalWorkspaceProvider = { activeWorkspace?.kind == WorkspaceKind.LOCAL },
        onSetUnreadBadge = { /* Reserved for launcher badge / notification integration */ },
        onNotify = { title, body, url ->
            if (!destroyed) onNotification(title, body, url)
        },
        onOpenExternal = { url ->
            if (!destroyed) openExternalUrl(url)
        },
        onStartOAuth = { kind, provider, authUrl, startPath ->
            val ws = activeWorkspace ?: return@BryfoJsBridge
            runCatching {
                oauthCoordinator.startOAuth(
                    workspace = ws,
                    kind = kind,
                    provider = provider,
                    authUrl = authUrl,
                    startPath = startPath,
                )
            }
        },
        onOpenSwitcher = {
            if (!destroyed) onOpenSwitcher()
        },
        onOpenSettings = {
            if (!destroyed) onOpenSettings()
        },
        onAppearanceChanged = { state ->
            if (!destroyed) onAppearanceChanged(state)
        },
        onSaveBase64File = { filename, mimeType, base64Data ->
            if (!destroyed) fileTransfer.saveBase64File(filename, mimeType, base64Data)
        },
        isOriginAllowed = { currentPageOriginAllowed && !destroyed },
        activeWorkspaceOriginProvider = { activeWorkspace?.url },
    )

    @SuppressLint("SetJavaScriptEnabled")
    fun attach(webView: WebView) {
        if (this.webView === webView) return
        this.webView?.removeJavascriptInterface(BryfoJsBridge.NATIVE_INTERFACE_NAME)
        this.webView = webView

        configureSettings(webView)
        configureCookies(webView)

        webView.addJavascriptInterface(jsBridge, BryfoJsBridge.NATIVE_INTERFACE_NAME)
        webView.webViewClient = createWebViewClient()
        webView.webChromeClient = createWebChromeClient()
        webView.setDownloadListener { url, userAgent, contentDisposition, mimeType, _ ->
            if (!destroyed) {
                fileTransfer.downloadWithCookies(url, userAgent, contentDisposition, mimeType)
            }
        }
    }

    fun loadWorkspace(workspace: WorkspaceConfig, targetPath: String? = null) {
        if (destroyed) return
        loadJob?.cancel()
        activeWorkspace = workspace
        currentPageOriginAllowed = false

        val baseUrl = NavigationGuard.normalizeOrigin(workspace.url)
        if (baseUrl == null) {
            onLoadingChanged(false)
            onLoadError("Invalid workspace URL")
            return
        }
        onLoadError(null)

        val resolvedUrl = try {
            NavigationGuard.resolveSameOriginPath(baseUrl, targetPath)
        } catch (_: IllegalArgumentException) {
            NavigationGuard.resolveSameOriginPath(baseUrl, null)
        }

        if (workspace.kind == WorkspaceKind.LOCAL) {
            onLoadingChanged(true)
            loadJob = scope.launch {
                try {
                    val (engineOrigin, setCookieHeader) = withContext(Dispatchers.IO) {
                        if (!localEngine.isRunning()) {
                            localEngine.start(preferredPort = DEFAULT_LOCAL_PORT)
                        }
                        val (engineBaseUrl, cookieHeader) = localEngine.bootstrapSessionCookie()
                        val normalizedEngineOrigin = NavigationGuard.normalizeOrigin(engineBaseUrl)
                            ?: baseUrl
                        Pair(normalizedEngineOrigin, cookieHeader)
                    }
                    setAndFlushLocalCookie(engineOrigin, setCookieHeader)
                    if (!destroyed && activeWorkspace?.id == workspace.id) {
                        if (engineOrigin != baseUrl) {
                            activeWorkspace = workspace.copy(url = engineOrigin)
                        }
                        val localTarget = try {
                            NavigationGuard.resolveSameOriginPath(engineOrigin, targetPath)
                        } catch (_: IllegalArgumentException) {
                            NavigationGuard.resolveSameOriginPath(engineOrigin, null)
                        }
                        webView?.loadUrl(localTarget)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    Log.e(TAG, "Failed to load local workspace", e)
                    if (!destroyed) {
                        onLoadingChanged(false)
                        onLoadError(e.message ?: e.javaClass.simpleName)
                    }
                }
            }
        } else {
            runOnMain {
                if (!destroyed && activeWorkspace?.id == workspace.id) {
                    webView?.loadUrl(resolvedUrl)
                }
            }
        }
    }

    fun reload() {
        runOnMain {
            if (!destroyed) webView?.reload()
        }
    }

    fun deliverOAuthResult(payloadJson: String) {
        if (destroyed) return
        val quoted = JSONObject.quote(payloadJson)
        val script = "window.__BRYFO_ANDROID_OAUTH_DONE__ && window.__BRYFO_ANDROID_OAUTH_DONE__(JSON.parse($quoted));"
        runOnMain {
            if (!destroyed && currentPageOriginAllowed) {
                webView?.evaluateJavascript(script, null)
            }
        }
    }

    fun handleBackPress(onFallbackExit: () -> Unit) {
        val wv = webView
        if (wv == null || destroyed) {
            onFallbackExit()
            return
        }
        runOnMain {
            if (destroyed) {
                onFallbackExit()
                return@runOnMain
            }
            wv.evaluateJavascript("Boolean(window.__BRYFO_HANDLE_BACK__ && window.__BRYFO_HANDLE_BACK__())") { result ->
                if (result == "true") {
                    return@evaluateJavascript
                }
                if (wv.canGoBack()) {
                    wv.goBack()
                } else {
                    onFallbackExit()
                }
            }
        }
    }

    fun clearOriginCookies(url: String) {
        val origin = NavigationGuard.normalizeOrigin(url) ?: return
        val cm = CookieManager.getInstance()
        val rawCookies = runCatching { cm.getCookie(origin) }.getOrNull()
        if (!rawCookies.isNullOrBlank()) {
            for (entry in rawCookies.split(';')) {
                val name = entry.substringBefore('=').trim()
                if (name.isEmpty()) continue
                cm.setCookie(origin, "$name=; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Path=/")
            }
            cm.flush()
        }
    }

    fun destroy() {
        if (destroyed) return
        destroyed = true
        loadJob?.cancel()
        loadJob = null
        currentPageOriginAllowed = false
        scope.cancel()
        fileTransfer.clearPendingChooser()

        val wv = webView
        webView = null
        if (wv != null) {
            runOnMain {
                runCatching {
                    wv.stopLoading()
                    wv.removeJavascriptInterface(BryfoJsBridge.NATIVE_INTERFACE_NAME)
                    wv.webViewClient = WebViewClient()
                    wv.webChromeClient = null
                    wv.clearHistory()
                    wv.destroy()
                }
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    @Suppress("DEPRECATION")
    private fun configureSettings(wv: WebView) {
        val settings = wv.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.databaseEnabled = false
        settings.allowFileAccess = false
        settings.allowContentAccess = false
        settings.allowFileAccessFromFileURLs = false
        settings.allowUniversalAccessFromFileURLs = false
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        settings.setSupportMultipleWindows(false)
        settings.javaScriptCanOpenWindowsAutomatically = false
        settings.safeBrowsingEnabled = true
        settings.mediaPlaybackRequiresUserGesture = true
        settings.setSupportZoom(true)
        settings.builtInZoomControls = true
        settings.displayZoomControls = false

        val defaultUa = settings.userAgentString.orEmpty()
        if (!defaultUa.contains("BryfoMobile/")) {
            settings.userAgentString = "$defaultUa BryfoMobile/${BuildConfig.VERSION_NAME}".trim()
        }

        if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_AUTHENTICATION)) {
            WebSettingsCompat.setWebAuthenticationSupport(
                settings,
                WebSettingsCompat.WEB_AUTHENTICATION_SUPPORT_FOR_APP,
            )
        }
    }

    private fun configureCookies(wv: WebView) {
        val cm = CookieManager.getInstance()
        cm.setAcceptCookie(true)
        cm.setAcceptThirdPartyCookies(wv, false)
    }

    private fun createWebViewClient(): WebViewClient = object : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            val targetUrl = request.url?.toString() ?: return true
            val wsUrl = activeWorkspace?.url ?: return true
            val decision = NavigationGuard.classifyNavigation(targetUrl, wsUrl)

            if (!request.isForMainFrame) {
                // Always block dangerous schemes even inside subframes; allow benign http(s)/about:blank.
                return decision == NavDecision.BLOCK
            }

            return when (decision) {
                NavDecision.ALLOW_INTERNAL -> false
                NavDecision.OPEN_EXTERNAL -> {
                    openExternalUrl(targetUrl)
                    true
                }
                NavDecision.BLOCK -> true
            }
        }

        override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
            super.onPageStarted(view, url, favicon)
            if (destroyed) return
            onLoadingChanged(true)
            updateOriginFlagAndInjectBridge(view, url)
        }

        override fun onPageFinished(view: WebView, url: String?) {
            super.onPageFinished(view, url)
            if (destroyed) return
            onLoadingChanged(false)
            updateOriginFlagAndInjectBridge(view, url)
        }

        override fun onReceivedError(
            view: WebView,
            request: WebResourceRequest,
            error: WebResourceError,
        ) {
            super.onReceivedError(view, request, error)
            if (destroyed || !request.isForMainFrame) return
            val desc = error.description?.toString().orEmpty()
            Log.e(TAG, "Main frame load error (${error.errorCode}): $desc url=${request.url}")
            onLoadingChanged(false)
            onLoadError(desc.ifBlank { "Error ${error.errorCode}" })
        }

        override fun onReceivedSslError(
            view: WebView,
            handler: SslErrorHandler,
            error: SslError,
        ) {
            val ws = activeWorkspace
            if (ws == null || ws.kind != WorkspaceKind.SELF_HOSTED) {
                // Never bypass TLS errors for Cloud or Local workspaces.
                handler.cancel()
                return
            }

            val wsHostPort = NavigationGuard.extractHostPort(ws.url)
            val errHostPort = NavigationGuard.extractHostPort(error.url ?: ws.url)
            if (wsHostPort == null || errHostPort == null || wsHostPort != errHostPort) {
                handler.cancel()
                return
            }

            val cert = extractX509Certificate(error.certificate)
            if (cert == null) {
                handler.cancel()
                return
            }

            if (certPinTrust.isTrusted(errHostPort, cert)) {
                handler.proceed()
                return
            }

            val fingerprint = certPinTrust.computeSha256Fingerprint(cert)
            val handled = AtomicBoolean(false)
            val request = CertPromptRequest(
                requestId = UUID.randomUUID().toString(),
                hostPort = errHostPort,
                fingerprintSha256 = fingerprint,
                subject = cert.subjectX500Principal?.name.orEmpty(),
                issuer = cert.issuerX500Principal?.name.orEmpty(),
                onDecision = { trust ->
                    if (!handled.compareAndSet(false, true)) return@CertPromptRequest
                    if (trust && !destroyed) {
                        scope.launch {
                            val saved = runCatching { store.trustCert(errHostPort, fingerprint) }
                            if (saved.isSuccess && !destroyed) {
                                handler.proceed()
                            } else {
                                handler.cancel()
                            }
                        }
                    } else {
                        runOnMain { handler.cancel() }
                    }
                },
            )
            onCertPrompt(request)
        }

        override fun onRenderProcessGone(
            view: WebView,
            detail: RenderProcessGoneDetail,
        ): Boolean {
            onLoadingChanged(false)
            currentPageOriginAllowed = false
            return true
        }
    }

    private fun createWebChromeClient(): WebChromeClient = object : WebChromeClient() {
        override fun onShowFileChooser(
            webView: WebView,
            filePathCallback: android.webkit.ValueCallback<Array<Uri>>,
            fileChooserParams: FileChooserParams,
        ): Boolean {
            return fileTransfer.handleShowFileChooser(filePathCallback, fileChooserParams)
        }

        override fun onCreateWindow(
            view: WebView?,
            isDialog: Boolean,
            isUserGesture: Boolean,
            resultMsg: android.os.Message?,
        ): Boolean = false

        override fun onPermissionRequest(request: PermissionRequest?) {
            request?.deny()
        }
    }

    private fun updateOriginFlagAndInjectBridge(view: WebView, url: String?) {
        val ws = activeWorkspace
        val isAllowedHttpOrigin = ws != null &&
            !url.isNullOrBlank() &&
            !url.equals("about:blank", ignoreCase = true) &&
            NavigationGuard.classifyNavigation(url, ws.url) == NavDecision.ALLOW_INTERNAL

        currentPageOriginAllowed = isAllowedHttpOrigin
        if (isAllowedHttpOrigin) {
            view.evaluateJavascript(BryfoJsBridge.BRIDGE_INJECTION_JS, null)
        }
    }

    private suspend fun setAndFlushLocalCookie(
        baseUrl: String,
        setCookieHeader: String,
    ) {
        val cookieHeader = setCookieHeader.trim()
        if (cookieHeader.isEmpty()) return

        withContext(Dispatchers.Main) {
            suspendCancellableCoroutine { cont ->
                val cm = CookieManager.getInstance()
                cm.setCookie(baseUrl, cookieHeader) {
                    cm.flush()
                    if (cont.isActive) cont.resume(Unit)
                }
            }
        }
    }

    private fun extractX509Certificate(sslCert: SslCertificate?): X509Certificate? {
        if (sslCert == null) return null
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            return sslCert.x509Certificate
        }
        return runCatching {
            val bundle = SslCertificate.saveState(sslCert)
            val bytes = bundle.getByteArray(BUNDLE_X509_CERT_KEY) ?: return@runCatching null
            val factory = CertificateFactory.getInstance("X.509")
            factory.generateCertificate(ByteArrayInputStream(bytes)) as? X509Certificate
        }.getOrNull()
    }

    private fun openExternalUrl(rawUrl: String) {
        if (!NavigationGuard.isAllowedExternalUrl(rawUrl)) return
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(rawUrl)).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            if (context !is Activity) {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
        }
        try {
            context.startActivity(intent)
        } catch (_: ActivityNotFoundException) {
            // No handler installed for this URI scheme.
        }
    }

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }

    companion object {
        private const val TAG = "BryfoWebView"
        private const val DEFAULT_LOCAL_PORT = 18470
        private const val BUNDLE_X509_CERT_KEY = "x509-certificate"
    }
}
