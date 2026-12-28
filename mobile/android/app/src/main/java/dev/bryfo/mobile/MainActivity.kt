package dev.bryfo.mobile

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import android.view.ViewGroup
import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import dev.bryfo.mobile.background.MailSyncWorker
import dev.bryfo.mobile.background.NotificationHelper
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.ui.BryfoMobileTheme
import dev.bryfo.mobile.ui.BryfoThemeTokens
import dev.bryfo.mobile.ui.CertPromptDialog
import dev.bryfo.mobile.ui.MigrationDialog
import dev.bryfo.mobile.ui.OnboardingScreen
import dev.bryfo.mobile.ui.SettingsSheet
import dev.bryfo.mobile.ui.Strings
import dev.bryfo.mobile.ui.WorkspaceSheet
import dev.bryfo.mobile.webview.BryfoWebViewController
import dev.bryfo.mobile.webview.FileTransferHelper
import dev.bryfo.mobile.workspace.AppearanceState
import dev.bryfo.mobile.workspace.CertPromptRequest
import dev.bryfo.mobile.workspace.DiscoveryResult
import dev.bryfo.mobile.workspace.WorkspaceConfig
import dev.bryfo.mobile.workspace.WorkspaceKind
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale

class MainActivity : ComponentActivity() {

    private lateinit var app: BryfoApp
    private lateinit var fileTransferHelper: FileTransferHelper
    private lateinit var webViewController: BryfoWebViewController

    private val appearanceFlow by lazy {
        MutableStateFlow(defaultAppearanceState())
    }

    private var webLoading by mutableStateOf(false)
    private var webLoadError by mutableStateOf<String?>(null)
    private var showWorkspaceSheet by mutableStateOf(false)
    private var showSettingsSheet by mutableStateOf(false)
    private var showMigrationDialog by mutableStateOf(false)
    private var reopenedOnboarding by mutableStateOf(false)
    private var pendingCertPrompt by mutableStateOf<CertPromptRequest?>(null)
    private var storeReady by mutableStateOf(false)
    private var lastLoadedWorkspaceKey: String? = null
    private var lastObservedLocalUrl: String? = null

    // Registered unconditionally in onCreate before STARTED state.
    private val notificationPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { _ ->
            // Non-blocking: notifications gracefully remain disabled if denied.
        }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)

        app = application as BryfoApp

        // Initialize FileTransferHelper before setContent so ActivityResultLauncher registers safely.
        fileTransferHelper = FileTransferHelper(this, app.certPinTrust)

        webViewController = BryfoWebViewController(
            context = this,
            store = app.workspaceStore,
            localEngine = app.localEngineHost,
            certPinTrust = app.certPinTrust,
            oauthCoordinator = app.oauthCoordinator,
            fileTransfer = fileTransferHelper,
            onAppearanceChanged = { next ->
                appearanceFlow.value = next
                applySystemBarAppearance(next.resolvedTheme)
            },
            onOpenSwitcher = {
                showSettingsSheet = false
                showMigrationDialog = false
                showWorkspaceSheet = true
            },
            onOpenSettings = {
                showWorkspaceSheet = false
                showMigrationDialog = false
                showSettingsSheet = true
            },
            onCertPrompt = { req ->
                runOnUiThread {
                    pendingCertPrompt = req
                }
            },
            onNotification = { title, body, url ->
                app.notificationHelper.showSimpleNotification(title, body, url)
            },
            onLoadingChanged = { loading ->
                runOnUiThread {
                    webLoading = loading
                }
            },
            onLoadError = { message ->
                runOnUiThread {
                    webLoadError = message
                }
            },
        )

        applySystemBarAppearance(appearanceFlow.value.resolvedTheme)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                when {
                    pendingCertPrompt != null -> {
                        val req = pendingCertPrompt
                        pendingCertPrompt = null
                        req?.onDecision(false)
                    }

                    showMigrationDialog -> {
                        if (!app.migrationCoordinator.isRunning()) {
                            showMigrationDialog = false
                        }
                    }

                    showSettingsSheet -> showSettingsSheet = false
                    showWorkspaceSheet -> showWorkspaceSheet = false
                    reopenedOnboarding && app.workspaceStore.onboardingCompleted.value -> {
                        reopenedOnboarding = false
                    }

                    app.workspaceStore.onboardingCompleted.value -> {
                        webViewController.handleBackPress {
                            moveTaskToBack(true)
                        }
                    }

                    else -> moveTaskToBack(true)
                }
            }
        })

        // Ensure store is loaded before rendering onboarding vs workspace.
        lifecycleScope.launch {
            runCatching { app.workspaceStore.load() }
            storeReady = true
            handleIncomingIntent(intent)
        }

        // Observe local engine URL changes (e.g. after pause/resume binds a new ephemeral port).
        lifecycleScope.launch {
            app.localEngineHost.status.collect { snap ->
                val newUrl = snap.url?.takeIf { it.isNotBlank() } ?: return@collect
                if (snap.state == "running" && !snap.paused && newUrl != lastObservedLocalUrl) {
                    val prevUrl = lastObservedLocalUrl
                    lastObservedLocalUrl = newUrl
                    val localExists = app.workspaceStore.workspaces.value.any { it.kind == WorkspaceKind.LOCAL }
                    if (localExists && prevUrl != null) {
                        val updated = runCatching { app.workspaceStore.upsertLocalWorkspace(newUrl) }.getOrNull()
                        val active = app.workspaceStore.getActiveWorkspace()
                        if (updated != null && active?.kind == WorkspaceKind.LOCAL) {
                            lastLoadedWorkspaceKey = "${updated.id}|${updated.url}"
                            webViewController.loadWorkspace(updated)
                        }
                    }
                }
            }
        }

        setContent {
            val appearance by appearanceFlow.collectAsState()
            val onboardingCompleted by app.workspaceStore.onboardingCompleted.collectAsState()
            val workspaces by app.workspaceStore.workspaces.collectAsState()
            val activeWorkspaceId by app.workspaceStore.activeWorkspaceId.collectAsState()
            val settings by app.workspaceStore.settings.collectAsState()
            val trustedCerts by app.workspaceStore.trustedCerts.collectAsState()
            val engineSnapshot by app.localEngineHost.status.collectAsState()

            val strings = Strings.forLang(appearance.lang)
            val activeWorkspace = workspaces.firstOrNull { it.id == activeWorkspaceId }
                ?: workspaces.firstOrNull()
            val remoteWorkspaces = workspaces.filter { it.kind != WorkspaceKind.LOCAL }
            val hasLocalWorkspace = workspaces.any { it.kind == WorkspaceKind.LOCAL }

            LaunchedEffect(appearance.resolvedTheme) {
                applySystemBarAppearance(appearance.resolvedTheme)
            }

            BryfoMobileTheme(appearance = appearance) {
                val colors = BryfoThemeTokens.colors

                if (!storeReady) {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(colors.background)
                            .systemBarsPadding(),
                        contentAlignment = Alignment.Center,
                    ) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(28.dp),
                            strokeWidth = 2.5.dp,
                            color = colors.accent,
                        )
                    }
                } else if (!onboardingCompleted || reopenedOnboarding) {
                    OnboardingScreen(
                        strings = strings,
                        canDismiss = onboardingCompleted,
                        defaultCloudUrl = settings.defaultCloudUrl,
                        certPinTrust = app.certPinTrust,
                        engineStarting = engineSnapshot.state == "starting",
                        engineError = if (engineSnapshot.state == "error") engineSnapshot.error else null,
                        onToggleLang = {
                            val nextLang = if (strings.isZh) "en" else "zh-CN"
                            appearanceFlow.value = appearance.copy(lang = nextLang)
                        },
                        onDismiss = { reopenedOnboarding = false },
                        onChooseCloud = {
                            val ws = app.workspaceStore.upsertCloudWorkspace()
                            app.workspaceStore.selectWorkspace(ws.id)
                            reopenedOnboarding = false
                            lastLoadedWorkspaceKey = null
                            app.workspaceStore.setOnboardingCompleted(true)
                        },
                        onChooseSelfHosted = { name, url, discovery: DiscoveryResult? ->
                            val ws = app.workspaceStore.addSelfHostedWorkspace(
                                name = name,
                                url = url,
                                deploymentMode = discovery?.deploymentMode,
                                serverVersion = discovery?.serverVersion,
                            )
                            app.workspaceStore.selectWorkspace(ws.id)
                            reopenedOnboarding = false
                            lastLoadedWorkspaceKey = null
                            app.workspaceStore.setOnboardingCompleted(true)
                        },
                        onChooseLocal = {
                            enableLocalWorkspaceAndSelect()
                            reopenedOnboarding = false
                            lastLoadedWorkspaceKey = null
                            app.workspaceStore.setOnboardingCompleted(true)
                        },
                    )
                } else {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(colors.background)
                            .systemBarsPadding()
                            .imePadding(),
                    ) {
                        AndroidView(
                            modifier = Modifier.fillMaxSize(),
                            factory = { ctx ->
                                WebView(ctx).apply {
                                    layoutParams = ViewGroup.LayoutParams(
                                        ViewGroup.LayoutParams.MATCH_PARENT,
                                        ViewGroup.LayoutParams.MATCH_PARENT,
                                    )
                                    webViewController.attach(this)
                                }
                            },
                            update = {
                                val target = activeWorkspace ?: return@AndroidView
                                val key = "${target.id}|${target.url}"
                                if (key != lastLoadedWorkspaceKey) {
                                    lastLoadedWorkspaceKey = key
                                    webViewController.loadWorkspace(target)
                                }
                            },
                        )

                        if (webLoading) {
                            LinearProgressIndicator(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(2.dp)
                                    .align(Alignment.TopCenter),
                                color = colors.accent,
                                trackColor = colors.surfaceSecondary,
                            )
                        }

                        // Error retry overlay when local engine or main WebView load fails
                        val activeErrorText = when {
                            activeWorkspace?.kind == WorkspaceKind.LOCAL &&
                                engineSnapshot.state == "error" &&
                                !engineSnapshot.error.isNullOrBlank() -> engineSnapshot.error
                            !webLoadError.isNullOrBlank() -> webLoadError
                            else -> null
                        }

                        if (activeErrorText != null) {
                            Box(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .background(colors.background.copy(alpha = 0.96f))
                                    .padding(24.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Surface(
                                    modifier = Modifier.fillMaxWidth(),
                                    shape = RoundedCornerShape(colors.cardRadius),
                                    color = colors.surface,
                                    border = BorderStroke(colors.borderWidth, colors.border),
                                ) {
                                    Column(
                                        modifier = Modifier.padding(20.dp),
                                        horizontalAlignment = Alignment.CenterHorizontally,
                                        verticalArrangement = Arrangement.spacedBy(12.dp),
                                    ) {
                                        Icon(
                                            imageVector = Icons.Outlined.ErrorOutline,
                                            contentDescription = null,
                                            tint = colors.danger,
                                            modifier = Modifier.size(32.dp),
                                        )
                                        Text(
                                            text = strings.engineErrorTitle,
                                            style = MaterialTheme.typography.titleMedium,
                                            color = colors.foreground,
                                            textAlign = TextAlign.Center,
                                        )
                                        Text(
                                            text = activeErrorText,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = colors.muted,
                                            textAlign = TextAlign.Center,
                                        )
                                        Spacer(modifier = Modifier.height(4.dp))
                                        Row(
                                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                                        ) {
                                            OutlinedButton(
                                                onClick = { showWorkspaceSheet = true },
                                                shape = RoundedCornerShape(colors.buttonRadius),
                                                border = BorderStroke(1.dp, colors.border),
                                            ) {
                                                Text(strings.engineOpenSwitcherBtn, color = colors.foreground)
                                            }
                                            Button(
                                                onClick = {
                                                    webLoadError = null
                                                    val target = activeWorkspace
                                                    lifecycleScope.launch {
                                                        if (target?.kind == WorkspaceKind.LOCAL) {
                                                            val ws = runCatching { enableLocalWorkspaceAndSelect() }.getOrNull()
                                                            if (ws != null) {
                                                                lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                                                webViewController.loadWorkspace(ws)
                                                            }
                                                        } else if (target != null) {
                                                            webViewController.loadWorkspace(target)
                                                        }
                                                    }
                                                },
                                                shape = RoundedCornerShape(colors.buttonRadius),
                                                colors = ButtonDefaults.buttonColors(
                                                    containerColor = colors.accent,
                                                    contentColor = colors.accentForeground,
                                                ),
                                            ) {
                                                Text(strings.engineRetryBtn)
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        if (showWorkspaceSheet) {
                            WorkspaceSheet(
                                strings = strings,
                                workspaces = workspaces,
                                activeWorkspaceId = activeWorkspace?.id.orEmpty(),
                                engineSnapshot = engineSnapshot,
                                certPinTrust = app.certPinTrust,
                                onDismiss = { showWorkspaceSheet = false },
                                onSelectWorkspace = { ws ->
                                    lifecycleScope.launch {
                                        app.workspaceStore.selectWorkspace(ws.id)
                                        lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                        webViewController.loadWorkspace(ws)
                                    }
                                },
                                onAddCloud = {
                                    val ws = app.workspaceStore.upsertCloudWorkspace()
                                    app.workspaceStore.selectWorkspace(ws.id)
                                    lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                    webViewController.loadWorkspace(ws)
                                },
                                onAddSelfHosted = { name, url, discovery ->
                                    val ws = app.workspaceStore.addSelfHostedWorkspace(
                                        name = name,
                                        url = url,
                                        deploymentMode = discovery?.deploymentMode,
                                        serverVersion = discovery?.serverVersion,
                                    )
                                    app.workspaceStore.selectWorkspace(ws.id)
                                    lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                    webViewController.loadWorkspace(ws)
                                },
                                onEnableLocal = {
                                    val ws = enableLocalWorkspaceAndSelect()
                                    lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                    webViewController.loadWorkspace(ws)
                                },
                                onDeleteWorkspace = { target ->
                                    if (workspaces.size <= 1) return@WorkspaceSheet
                                    webViewController.clearOriginCookies(target.url)
                                    app.oauthCoordinator.clearWorkspace(target.id)
                                    if (target.kind == WorkspaceKind.LOCAL) {
                                        withContext(Dispatchers.IO) {
                                            app.localEngineHost.stop()
                                        }
                                        MailSyncWorker.cancel(this@MainActivity)
                                        lastObservedLocalUrl = null
                                    }
                                    app.workspaceStore.removeWorkspace(target.id)
                                    lastLoadedWorkspaceKey = null
                                },
                                onRestartEngine = {
                                    withContext(Dispatchers.IO) {
                                        app.localEngineHost.restart(LocalEngineHost.DEFAULT_PORT)
                                    }
                                    val newUrl = app.localEngineHost.status.value.url
                                    if (!newUrl.isNullOrBlank()) {
                                        lastObservedLocalUrl = newUrl
                                        val ws = app.workspaceStore.upsertLocalWorkspace(newUrl)
                                        if (activeWorkspace?.kind == WorkspaceKind.LOCAL) {
                                            lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                            webViewController.loadWorkspace(ws)
                                        }
                                    }
                                },
                                onOpenMigration = { showMigrationDialog = true },
                                onOpenSettings = { showSettingsSheet = true },
                            )
                        }

                        if (showSettingsSheet) {
                            SettingsSheet(
                                strings = strings,
                                settings = settings,
                                trustedCerts = trustedCerts,
                                recentLogs = { app.localEngineHost.getRecentLogs() },
                                hasLocalWorkspace = hasLocalWorkspace,
                                onDismiss = { showSettingsSheet = false },
                                onUpdateSyncSettings = { intervalMinutes, wifiOnly ->
                                    app.workspaceStore.updateSettings {
                                        it.copy(
                                            syncIntervalMinutes = intervalMinutes,
                                            wifiOnlySync = wifiOnly,
                                        )
                                    }
                                    if (hasLocalWorkspace && intervalMinutes > 0) {
                                        MailSyncWorker.schedule(this@MainActivity, intervalMinutes, wifiOnly)
                                    } else {
                                        MailSyncWorker.cancel(this@MainActivity)
                                    }
                                },
                                onSyncNow = {
                                    withContext(Dispatchers.IO) {
                                        if (!app.localEngineHost.isRunning()) {
                                            app.localEngineHost.start(LocalEngineHost.DEFAULT_PORT)
                                        }
                                        app.localEngineHost.syncNowForBackground()
                                    }
                                },
                                onRequestNotificationPermission = ::requestNotificationPermissionIfNeeded,
                                onRemoveTrustedCert = { hostPort ->
                                    app.workspaceStore.removeTrustedCert(hostPort)
                                },
                                onRerunOnboarding = {
                                    reopenedOnboarding = true
                                },
                            )
                        }

                        if (showMigrationDialog) {
                            MigrationDialog(
                                strings = strings,
                                remoteWorkspaces = remoteWorkspaces,
                                coordinator = app.migrationCoordinator,
                                localEngine = app.localEngineHost,
                                onFocusSourceWorkspace = { source ->
                                    lifecycleScope.launch {
                                        app.workspaceStore.selectWorkspace(source.id)
                                        lastLoadedWorkspaceKey = "${source.id}|${source.url}"
                                        webViewController.loadWorkspace(source)
                                    }
                                },
                                onOpenLocalWorkspace = {
                                    val ws = enableLocalWorkspaceAndSelect()
                                    lastLoadedWorkspaceKey = "${ws.id}|${ws.url}"
                                    webViewController.loadWorkspace(ws)
                                },
                                onDismiss = { showMigrationDialog = false },
                            )
                        }
                    }
                }

                pendingCertPrompt?.let { req ->
                    CertPromptDialog(
                        request = req,
                        strings = strings,
                        onReject = {
                            pendingCertPrompt = null
                            req.onDecision(false)
                        },
                        onTrust = {
                            pendingCertPrompt = null
                            req.onDecision(true)
                        },
                    )
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        if (storeReady) {
            handleIncomingIntent(intent)
        }
    }

    override fun onDestroy() {
        webViewController.destroy()
        super.onDestroy()
    }

    private fun handleIncomingIntent(intent: Intent?) {
        if (intent == null) return

        // 1. Check `bryfo://` OAuth callback deep links
        val data = intent.data
        if (data != null && data.scheme.equals("bryfo", ignoreCase = true)) {
            val result = app.oauthCoordinator.handleDeepLink(data)
            if (result != null) {
                lifecycleScope.launch {
                    val target = app.workspaceStore.getWorkspace(result.workspaceId)
                    if (target != null) {
                        val wasActive = app.workspaceStore.activeWorkspaceId.value == target.id
                        app.workspaceStore.selectWorkspace(target.id)
                        if (!wasActive) {
                            lastLoadedWorkspaceKey = "${target.id}|${target.url}"
                            webViewController.loadWorkspace(target)
                        }
                    }
                    webViewController.deliverOAuthResult(result.payloadJson)
                }
                return
            }
        }

        // 2. Check notification click target URL
        val targetPath = intent.getStringExtra(NotificationHelper.EXTRA_TARGET_URL)
        if (!targetPath.isNullOrBlank()) {
            intent.removeExtra(NotificationHelper.EXTRA_TARGET_URL)
            lifecycleScope.launch {
                val active = app.workspaceStore.getActiveWorkspace()
                    ?: app.workspaceStore.workspaces.value.firstOrNull()
                    ?: return@launch
                lastLoadedWorkspaceKey = "${active.id}|${active.url}"
                webViewController.loadWorkspace(active, targetPath = targetPath)
            }
        }
    }

    private suspend fun enableLocalWorkspaceAndSelect(): WorkspaceConfig {
        val url = withContext(Dispatchers.IO) {
            app.localEngineHost.start(LocalEngineHost.DEFAULT_PORT)
            app.localEngineHost.status.value.url
                ?: "http://127.0.0.1:${LocalEngineHost.DEFAULT_PORT}"
        }
        lastObservedLocalUrl = url
        val ws = app.workspaceStore.upsertLocalWorkspace(url)
        app.workspaceStore.selectWorkspace(ws.id)

        val settings = app.workspaceStore.settings.value
        if (settings.syncIntervalMinutes > 0) {
            MailSyncWorker.schedule(this, settings.syncIntervalMinutes, settings.wifiOnlySync)
        }
        requestNotificationPermissionIfNeeded()
        return ws
    }

    private fun requestNotificationPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val granted = ContextCompat.checkSelfPermission(
                this,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) {
                notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
        }
    }

    private fun applySystemBarAppearance(resolvedTheme: String) {
        val isDark = resolvedTheme.equals("dark", ignoreCase = true)
        WindowInsetsControllerCompat(window, window.decorView).apply {
            isAppearanceLightStatusBars = !isDark
            isAppearanceLightNavigationBars = !isDark
        }
    }

    private fun defaultAppearanceState(): AppearanceState {
        val nightMode = resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK
        val theme = if (nightMode == Configuration.UI_MODE_NIGHT_YES) "dark" else "light"
        val lang = if (Locale.getDefault().language.lowercase(Locale.ROOT).startsWith("zh")) {
            "zh-CN"
        } else {
            "en"
        }
        return AppearanceState(
            skin = "contrast",
            resolvedTheme = theme,
            lang = lang,
        )
    }
}
