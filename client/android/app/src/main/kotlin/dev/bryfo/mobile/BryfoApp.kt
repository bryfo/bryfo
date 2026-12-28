package dev.bryfo.mobile

import android.app.Application
import android.content.ComponentCallbacks2
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import dev.bryfo.mobile.background.NotificationHelper
import dev.bryfo.mobile.engine.LocalEngineHost
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.Executors

/**
 * Application singleton holding the embedded [LocalEngineHost] and [NotificationHelper].
 *
 * Observes [ProcessLifecycleOwner] so the Go engine pauses IMAP IDLE connections when the
 * app moves to the background and resumes seamlessly on foreground return.
 */
class BryfoApp : Application(), DefaultLifecycleObserver {

    lateinit var notificationHelper: NotificationHelper
        private set

    lateinit var localEngineHost: LocalEngineHost
        private set

    private val lifecycleExecutor = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "bryfo-engine-lifecycle").apply { isDaemon = true }
    }

    private val eventListeners = CopyOnWriteArrayList<(kind: String, payloadJson: String) -> Unit>()

    override fun onCreate() {
        super<Application>.onCreate()

        notificationHelper = NotificationHelper(this).apply {
            ensureChannels()
        }

        localEngineHost = LocalEngineHost(this) { kind, payloadJson ->
            notificationHelper.handleEngineEvent(kind, payloadJson)
            dispatchEngineEvent(kind, payloadJson)
        }

        ProcessLifecycleOwner.get().lifecycle.addObserver(this)
    }

    fun addEngineEventListener(listener: (kind: String, payloadJson: String) -> Unit) {
        eventListeners.addIfAbsent(listener)
    }

    fun removeEngineEventListener(listener: (kind: String, payloadJson: String) -> Unit) {
        eventListeners.remove(listener)
    }

    fun dispatchEngineEvent(kind: String, payloadJson: String) {
        for (listener in eventListeners) {
            listener(kind, payloadJson)
        }
    }

    override fun onStart(owner: LifecycleOwner) {
        lifecycleExecutor.execute {
            if (localEngineHost.isPaused()) {
                runCatching { localEngineHost.resume() }
            }
        }
    }

    override fun onStop(owner: LifecycleOwner) {
        lifecycleExecutor.execute {
            if (localEngineHost.isRunning() && !localEngineHost.isPaused()) {
                runCatching { localEngineHost.pause() }
            }
        }
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        @Suppress("DEPRECATION")
        if (
            level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN ||
            level == ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW ||
            level == ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL
        ) {
            lifecycleExecutor.execute { localEngineHost.trimMemory() }
        }
    }
}
