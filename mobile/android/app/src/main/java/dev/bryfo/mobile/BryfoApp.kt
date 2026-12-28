package dev.bryfo.mobile

import android.app.Application
import android.content.ComponentCallbacks2
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import dev.bryfo.mobile.background.MailSyncWorker
import dev.bryfo.mobile.background.NotificationHelper
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.migration.AndroidMigrationCoordinator
import dev.bryfo.mobile.webview.OAuthCoordinator
import dev.bryfo.mobile.workspace.CertPinTrust
import dev.bryfo.mobile.workspace.WorkspaceKind
import dev.bryfo.mobile.workspace.WorkspaceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

class BryfoApp : Application() {

    val appScope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    lateinit var workspaceStore: WorkspaceStore
        private set

    lateinit var certPinTrust: CertPinTrust
        private set

    lateinit var notificationHelper: NotificationHelper
        private set

    lateinit var localEngineHost: LocalEngineHost
        private set

    lateinit var migrationCoordinator: AndroidMigrationCoordinator
        private set

    lateinit var oauthCoordinator: OAuthCoordinator
        private set

    override fun onCreate() {
        super.onCreate()

        workspaceStore = WorkspaceStore(this)
        certPinTrust = CertPinTrust(workspaceStore)
        notificationHelper = NotificationHelper(this).apply {
            ensureChannels()
        }
        localEngineHost = LocalEngineHost(
            context = this,
            onDomainEvent = { kind, payloadJson ->
                notificationHelper.handleEngineEvent(kind, payloadJson)
            },
        )
        migrationCoordinator = AndroidMigrationCoordinator(
            context = this,
            certPinTrust = certPinTrust,
        )
        oauthCoordinator = OAuthCoordinator(this)

        appScope.launch {
            runCatching { migrationCoordinator.cleanupOrphanTempFiles() }
            runCatching { workspaceStore.load() }
            val hasLocal = workspaceStore.workspaces.value.any { it.kind == WorkspaceKind.LOCAL }
            if (hasLocal) {
                val settings = workspaceStore.settings.value
                if (settings.syncIntervalMinutes > 0) {
                    MailSyncWorker.schedule(
                        context = this@BryfoApp,
                        intervalMinutes = settings.syncIntervalMinutes,
                        wifiOnly = settings.wifiOnlySync,
                    )
                }
            }
        }

        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStop(owner: LifecycleOwner) {
                if (localEngineHost.isRunning()) {
                    appScope.launch {
                        runCatching { localEngineHost.pause() }
                    }
                }
            }

            override fun onStart(owner: LifecycleOwner) {
                if (localEngineHost.status.value.paused) {
                    appScope.launch {
                        runCatching { localEngineHost.resume() }
                    }
                }
            }
        })
    }

    @Suppress("DEPRECATION")
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level == ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN ||
            level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW
        ) {
            appScope.launch {
                runCatching { localEngineHost.trimMemory() }
            }
        }
    }
}
