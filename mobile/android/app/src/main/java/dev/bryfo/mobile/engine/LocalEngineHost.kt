package dev.bryfo.mobile.engine

import android.content.Context
import dev.bryfo.mobile.workspace.LocalEngineSnapshot
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import mobilecore.Config
import mobilecore.Engine
import mobilecore.EventListener
import mobilecore.Mobilecore
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.net.Proxy
import java.util.concurrent.TimeUnit

/**
 * Lifecycle host for the embedded Go/SQLite `mobilecore` engine on Android.
 *
 * Implements [mobilecore.EventListener] to forward structured domain events (`mail.new`,
 * `mail.otp`, `engine.paused`, `engine.resumed`, `engine.error`) and retain a bounded
 * ring buffer of recent runtime logs for diagnostics.
 */
class LocalEngineHost(
    private val context: Context,
    private val onDomainEvent: (kind: String, payloadJson: String) -> Unit,
) : EventListener {

    private val lifecycleLock = Any()
    private val logLock = Any()
    private val recentLogs = ArrayDeque<String>(MAX_LOG_LINES)

    @Volatile
    private var engine: Engine? = null

    private val _status = MutableStateFlow(LocalEngineSnapshot())
    val status: StateFlow<LocalEngineSnapshot> = _status.asStateFlow()

    private val localHttpClient = OkHttpClient.Builder()
        .proxy(Proxy.NO_PROXY)
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(5, TimeUnit.SECONDS)
        .followRedirects(false)
        .followSslRedirects(false)
        .build()

    fun start(preferredPort: Int = DEFAULT_PORT) {
        synchronized(lifecycleLock) {
            val current = engine
            if (current != null) {
                if (current.isRunning()) {
                    _status.value = snapshotFrom(current, state = "running")
                    return
                }
                if (current.isPaused()) {
                    resumeLocked(current)
                    return
                }
            }

            _status.value = LocalEngineSnapshot(state = "starting", port = preferredPort)
            try {
                val appContext = context.applicationContext
                val dataDir = File(appContext.filesDir, DATA_DIR_NAME)
                val encryptionKey = KeystoreMasterKey.getOrCreate(dataDir)
                val webDistDir = WebAssetExtractor.ensureExtracted(appContext)

                val cfg = Config().apply {
                    setDataDir(dataDir.absolutePath)
                    setWebDistDir(webDistDir.absolutePath)
                    setEncryptionKey(encryptionKey)
                    setPreferredPort(preferredPort.toLong())
                    setWorkerConcurrency(DEFAULT_WORKER_CONCURRENCY)
                    setEnableIDLE(true)
                    setLogLevel("info")
                }

                val started = Mobilecore.startWithConfig(cfg)
                started.setEventListener(this)
                engine = started
                _status.value = snapshotFrom(started, state = "running")
            } catch (e: Exception) {
                engine = null
                _status.value = LocalEngineSnapshot(
                    state = "error",
                    port = 0,
                    url = null,
                    error = e.message ?: e.javaClass.simpleName,
                    paused = false,
                )
                throw e
            }
        }
    }

    fun restart(preferredPort: Int = DEFAULT_PORT) {
        synchronized(lifecycleLock) {
            stopLocked()
            start(preferredPort)
        }
    }

    fun pause() {
        synchronized(lifecycleLock) {
            val current = engine ?: return
            if (current.isPaused()) {
                _status.value = snapshotFrom(current, state = "paused")
                return
            }
            try {
                current.pause()
                _status.value = snapshotFrom(current, state = "paused")
            } catch (e: Exception) {
                _status.value = _status.value.copy(
                    state = "error",
                    error = e.message ?: e.javaClass.simpleName,
                )
                throw e
            }
        }
    }

    fun resume() {
        synchronized(lifecycleLock) {
            val current = engine ?: run {
                start(DEFAULT_PORT)
                return
            }
            if (current.isRunning() && !current.isPaused()) {
                _status.value = snapshotFrom(current, state = "running")
                return
            }
            resumeLocked(current)
        }
    }

    fun stop() {
        synchronized(lifecycleLock) {
            stopLocked()
        }
    }

    fun syncNowForBackground(): Int {
        val current = synchronized(lifecycleLock) { engine }
            ?: throw IllegalStateException("Local engine is not initialized")
        return current.syncNow().toInt()
    }

    /**
     * Releases cached memory in the embedded Go runtime and SQLite page cache when
     * Android reports UI hiding or memory pressure. Uses reflection until the rebuilt
     * `mobilecore.aar` exposes `Engine.trimMemory()` directly.
     */
    fun trimMemory() {
        val current = synchronized(lifecycleLock) { engine } ?: return
        runCatching { current.trimMemory() }
    }

    /**
     * Exchanges the loopback-only boot token for an `HttpOnly` `bryfo_session` cookie.
     *
     * @return `Pair(baseUrl, setCookieHeader)` where `setCookieHeader` is the raw
     * `Set-Cookie` value for `bryfo_session`, suitable for `CookieManager.setCookie`.
     */
    fun bootstrapSessionCookie(): Pair<String, String> {
        val current = synchronized(lifecycleLock) { engine }
            ?: throw IllegalStateException("Local engine is not running")
        if (!current.isRunning()) {
            throw IllegalStateException("Local engine HTTP server is not running")
        }

        val baseUrl = current.baseURL().trimEnd('/')
        val bootToken = current.bootToken()
        if (baseUrl.isEmpty() || bootToken.isEmpty()) {
            throw IllegalStateException("Local engine did not expose loopback URL or boot token")
        }

        val request = Request.Builder()
            .url("$baseUrl/api/v1/auth/local/bootstrap")
            .header("X-Bryfo-Local-Boot", bootToken)
            .post("{}".toRequestBody("application/json".toMediaType()))
            .build()

        localHttpClient.newCall(request).execute().use { response ->
            if (!response.isSuccessful) {
                throw IllegalStateException("Local session bootstrap failed with HTTP ${response.code}")
            }
            val sessionCookie = response.headers("Set-Cookie")
                .firstOrNull { header -> header.trimStart().startsWith("bryfo_session=") }
                ?: throw IllegalStateException(
                    "Local session bootstrap succeeded without returning bryfo_session cookie",
                )
            return Pair(baseUrl, sessionCookie)
        }
    }

    fun isRunning(): Boolean {
        val current = engine ?: return false
        return current.isRunning()
    }

    fun getRecentLogs(): List<String> = synchronized(logLock) {
        recentLogs.toList()
    }

    override fun onEvent(kind: String?, payloadJSON: String?) {
        val safeKind = kind?.takeIf { it.isNotBlank() } ?: return
        val safePayload = payloadJSON ?: "{}"
        when (safeKind) {
            "engine.paused" -> {
                val current = engine
                if (current != null) {
                    _status.value = snapshotFrom(current, state = "paused")
                }
            }
            "engine.resumed" -> {
                val current = engine
                if (current != null) {
                    _status.value = snapshotFrom(current, state = "running")
                }
            }
        }
        onDomainEvent(safeKind, safePayload)
    }

    override fun onLog(level: String?, message: String?) {
        val line = "[${level.orEmpty().uppercase()}] ${message.orEmpty()}"
        synchronized(logLock) {
            if (recentLogs.size >= MAX_LOG_LINES) {
                recentLogs.removeFirst()
            }
            recentLogs.addLast(line)
        }
    }

    private fun resumeLocked(current: Engine) {
        try {
            current.resume()
            _status.value = snapshotFrom(current, state = "running")
        } catch (e: Exception) {
            _status.value = snapshotFrom(current, state = "error").copy(
                error = e.message ?: e.javaClass.simpleName,
            )
            throw e
        }
    }

    private fun stopLocked() {
        val current = engine
        engine = null
        if (current != null) {
            runCatching { current.setEventListener(null) }
            runCatching { current.stop() }
        }
        _status.value = LocalEngineSnapshot(state = "stopped", port = 0, url = null, paused = false)
    }

    private fun snapshotFrom(current: Engine, state: String): LocalEngineSnapshot {
        return LocalEngineSnapshot(
            state = state,
            port = current.port().toInt(),
            url = current.baseURL().takeIf { it.isNotBlank() },
            error = null,
            paused = current.isPaused(),
        )
    }

    companion object {
        const val DEFAULT_PORT = 18470
        private const val DATA_DIR_NAME = "bryfo-local"
        private const val DEFAULT_WORKER_CONCURRENCY = 2L
        private const val MAX_LOG_LINES = 200
    }
}
