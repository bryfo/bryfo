package dev.bryfo.mobile.workspace

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Locale
import java.util.UUID

private val Context.workspaceDataStore: DataStore<Preferences> by preferencesDataStore(
    name = "bryfo_workspace_store",
)

private val KEY_STATE_JSON = stringPreferencesKey("state_json_v1")

/**
 * Persists Bryfo Android workspaces, active selection, settings, and pinned self-hosted
 * TLS certificate fingerprints using DataStore Preferences.
 *
 * Use [createInMemory] for pure JVM unit tests without an Android [Context].
 */
class WorkspaceStore private constructor(
    private val loadRaw: suspend () -> String?,
    private val saveRaw: suspend (String) -> Unit,
    private val nowMs: () -> Long = { System.currentTimeMillis() },
) {
    constructor(context: Context) : this(
        loadRaw = {
            context.applicationContext.workspaceDataStore.data.first()[KEY_STATE_JSON]
        },
        saveRaw = { encoded ->
            context.applicationContext.workspaceDataStore.edit { prefs ->
                prefs[KEY_STATE_JSON] = encoded
            }
        },
    )

    private val mutex = Mutex()

    private val _workspaces = MutableStateFlow<List<WorkspaceConfig>>(emptyList())
    val workspaces: StateFlow<List<WorkspaceConfig>> = _workspaces.asStateFlow()

    private val _activeWorkspaceId = MutableStateFlow<String?>(null)
    val activeWorkspaceId: StateFlow<String?> = _activeWorkspaceId.asStateFlow()

    private val _onboardingCompleted = MutableStateFlow(false)
    val onboardingCompleted: StateFlow<Boolean> = _onboardingCompleted.asStateFlow()

    private val _settings = MutableStateFlow(AndroidSettings())
    val settings: StateFlow<AndroidSettings> = _settings.asStateFlow()

    private val _trustedCerts = MutableStateFlow<List<TrustedCertPin>>(emptyList())
    val trustedCerts: StateFlow<List<TrustedCertPin>> = _trustedCerts.asStateFlow()

    suspend fun load() = mutex.withLock {
        val raw = loadRaw() ?: return@withLock
        if (raw.isBlank()) return@withLock
        parseAndApply(raw)
    }

    fun getActiveWorkspace(): WorkspaceConfig? {
        val id = _activeWorkspaceId.value ?: return null
        return _workspaces.value.firstOrNull { it.id == id }
    }

    fun getWorkspace(id: String): WorkspaceConfig? {
        return _workspaces.value.firstOrNull { it.id == id }
    }

    suspend fun upsertCloudWorkspace(): WorkspaceConfig = mutex.withLock {
        val cloudUrl = ServerDiscovery.normalizeServerUrl(_settings.value.defaultCloudUrl)
            ?: DEFAULT_CLOUD_URL
        val current = _workspaces.value.toMutableList()
        val idx = current.indexOfFirst { it.id == CLOUD_WORKSPACE_ID || it.kind == WorkspaceKind.CLOUD }
        val config = WorkspaceConfig(
            id = CLOUD_WORKSPACE_ID,
            name = "Bryfo Cloud",
            url = cloudUrl,
            kind = WorkspaceKind.CLOUD,
            deploymentMode = "cloud",
            serverVersion = if (idx >= 0) current[idx].serverVersion else null,
        )
        if (idx >= 0) {
            current[idx] = config
        } else {
            current.add(config)
        }
        _workspaces.value = current
        if (_activeWorkspaceId.value == null) {
            _activeWorkspaceId.value = config.id
        }
        persistLocked()
        config
    }

    suspend fun upsertLocalWorkspace(url: String): WorkspaceConfig = mutex.withLock {
        val normalized = ServerDiscovery.normalizeServerUrl(url)
            ?: throw IllegalArgumentException("Invalid local engine URL: $url")
        val current = _workspaces.value.toMutableList()
        val idx = current.indexOfFirst { it.id == LOCAL_WORKSPACE_ID || it.kind == WorkspaceKind.LOCAL }
        val config = WorkspaceConfig(
            id = LOCAL_WORKSPACE_ID,
            name = "Bryfo Local",
            url = normalized,
            kind = WorkspaceKind.LOCAL,
            deploymentMode = "local",
            serverVersion = if (idx >= 0) current[idx].serverVersion else null,
        )
        if (idx >= 0) {
            current[idx] = config
        } else {
            current.add(config)
        }
        _workspaces.value = current
        if (_activeWorkspaceId.value == null) {
            _activeWorkspaceId.value = config.id
        }
        persistLocked()
        config
    }

    suspend fun addSelfHostedWorkspace(
        name: String,
        url: String,
        deploymentMode: String? = null,
        serverVersion: String? = null,
    ): WorkspaceConfig = mutex.withLock {
        val normalized = ServerDiscovery.normalizeServerUrl(url)
            ?: throw IllegalArgumentException("Invalid server URL: $url")
        val targetOrigin = ServerDiscovery.originKey(normalized)
            ?: throw IllegalArgumentException("Invalid server origin: $url")

        val current = _workspaces.value.toMutableList()
        val existingIdx = current.indexOfFirst { existing ->
            ServerDiscovery.originKey(existing.url) == targetOrigin
        }
        if (existingIdx >= 0) {
            val existing = current[existingIdx]
            val merged = existing.copy(
                name = name.trim().ifEmpty { existing.name },
                deploymentMode = deploymentMode?.takeIf { it.isNotBlank() } ?: existing.deploymentMode,
                serverVersion = serverVersion?.takeIf { it.isNotBlank() } ?: existing.serverVersion,
            )
            current[existingIdx] = merged
            _workspaces.value = current
            if (_activeWorkspaceId.value == null) {
                _activeWorkspaceId.value = merged.id
            }
            persistLocked()
            return@withLock merged
        }

        val displayName = name.trim().ifEmpty {
            ServerDiscovery.hostPortOf(normalized) ?: normalized
        }
        val config = WorkspaceConfig(
            id = "self-${UUID.randomUUID()}",
            name = displayName,
            url = normalized,
            kind = WorkspaceKind.SELF_HOSTED,
            deploymentMode = deploymentMode?.takeIf { it.isNotBlank() },
            serverVersion = serverVersion?.takeIf { it.isNotBlank() },
        )
        current.add(config)
        _workspaces.value = current
        if (_activeWorkspaceId.value == null) {
            _activeWorkspaceId.value = config.id
        }
        persistLocked()
        config
    }

    suspend fun selectWorkspace(id: String) = mutex.withLock {
        if (_workspaces.value.none { it.id == id }) {
            throw IllegalArgumentException("Workspace not found: $id")
        }
        _activeWorkspaceId.value = id
        persistLocked()
    }

    suspend fun removeWorkspace(id: String): Boolean = mutex.withLock {
        val current = _workspaces.value
        if (current.size <= 1) {
            return@withLock false
        }
        val remaining = current.filterNot { it.id == id }
        if (remaining.size == current.size) {
            return@withLock false
        }
        _workspaces.value = remaining
        if (_activeWorkspaceId.value == id) {
            _activeWorkspaceId.value = remaining.firstOrNull()?.id
        }
        persistLocked()
        true
    }

    suspend fun setOnboardingCompleted(done: Boolean) = mutex.withLock {
        persistLocked(onboardingOverride = done)
        _onboardingCompleted.value = done
    }

    suspend fun updateSettings(transform: (AndroidSettings) -> AndroidSettings) = mutex.withLock {
        val next = transform(_settings.value)
        val normalizedCloud = ServerDiscovery.normalizeServerUrl(next.defaultCloudUrl)
            ?: DEFAULT_CLOUD_URL
        val clean = next.copy(
            defaultCloudUrl = normalizedCloud,
            syncIntervalMinutes = next.syncIntervalMinutes.coerceAtLeast(0),
        )
        _settings.value = clean
        persistLocked()
    }

    fun isCertTrusted(hostPort: String, fingerprintSha256: String): Boolean {
        val normalizedHost = normalizeHostPort(hostPort)
        val normalizedFp = normalizeFingerprint(fingerprintSha256)
        if (normalizedHost.isEmpty() || normalizedFp.isEmpty()) return false
        val expectedBytes = normalizedFp.toByteArray(StandardCharsets.US_ASCII)
        return _trustedCerts.value.any { pin ->
            normalizeHostPort(pin.hostPort) == normalizedHost &&
                MessageDigest.isEqual(
                    normalizeFingerprint(pin.fingerprintSha256).toByteArray(StandardCharsets.US_ASCII),
                    expectedBytes,
                )
        }
    }

    suspend fun trustCert(hostPort: String, fingerprintSha256: String) = mutex.withLock {
        val normalizedHost = normalizeHostPort(hostPort)
        val normalizedFp = normalizeFingerprint(fingerprintSha256)
        require(normalizedHost.isNotEmpty()) { "hostPort must not be empty" }
        require(normalizedFp.isNotEmpty()) { "fingerprintSha256 must not be empty" }

        val updated = _trustedCerts.value
            .filterNot { normalizeHostPort(it.hostPort) == normalizedHost }
            .toMutableList()
        updated.add(
            TrustedCertPin(
                hostPort = normalizedHost,
                fingerprintSha256 = normalizedFp,
                addedAtEpochMs = nowMs(),
            ),
        )
        _trustedCerts.value = updated
        persistLocked()
    }

    suspend fun removeTrustedCert(hostPort: String) = mutex.withLock {
        val normalizedHost = normalizeHostPort(hostPort)
        val updated = _trustedCerts.value.filterNot { normalizeHostPort(it.hostPort) == normalizedHost }
        if (updated.size != _trustedCerts.value.size) {
            _trustedCerts.value = updated
            persistLocked()
        }
    }

    private suspend fun persistLocked(onboardingOverride: Boolean? = null) = withContext(NonCancellable) {
        val root = JSONObject()
        root.put("version", 1)
        root.put("onboarding_completed", onboardingOverride ?: _onboardingCompleted.value)
        if (_activeWorkspaceId.value != null) {
            root.put("active_workspace_id", _activeWorkspaceId.value)
        }

        val wsArr = JSONArray()
        for (ws in _workspaces.value) {
            val obj = JSONObject()
            obj.put("id", ws.id)
            obj.put("name", ws.name)
            obj.put("url", ws.url)
            obj.put("kind", ws.kind.name)
            if (ws.deploymentMode != null) obj.put("deployment_mode", ws.deploymentMode)
            if (ws.serverVersion != null) obj.put("server_version", ws.serverVersion)
            wsArr.put(obj)
        }
        root.put("workspaces", wsArr)

        val settingsObj = JSONObject()
        val s = _settings.value
        settingsObj.put("default_cloud_url", s.defaultCloudUrl)
        settingsObj.put("sync_interval_minutes", s.syncIntervalMinutes)
        settingsObj.put("wifi_only_sync", s.wifiOnlySync)
        root.put("settings", settingsObj)

        val certArr = JSONArray()
        for (pin in _trustedCerts.value) {
            val obj = JSONObject()
            obj.put("host_port", pin.hostPort)
            obj.put("fingerprint_sha256", pin.fingerprintSha256)
            obj.put("added_at_epoch_ms", pin.addedAtEpochMs)
            certArr.put(obj)
        }
        root.put("trusted_certs", certArr)

        saveRaw(root.toString())
    }

    private fun parseAndApply(raw: String) {
        val root = JSONObject(raw)
        val parsedWorkspaces = mutableListOf<WorkspaceConfig>()
        val wsArr = root.optJSONArray("workspaces")
        if (wsArr != null) {
            for (i in 0 until wsArr.length()) {
                val obj = wsArr.optJSONObject(i) ?: continue
                val id = obj.optString("id").trim()
                val name = obj.optString("name").trim()
                val url = ServerDiscovery.normalizeServerUrl(obj.optString("url")) ?: continue
                val kind = runCatching {
                    WorkspaceKind.valueOf(obj.optString("kind").uppercase(Locale.US))
                }.getOrNull() ?: continue
                if (id.isEmpty()) continue
                parsedWorkspaces.add(
                    WorkspaceConfig(
                        id = id,
                        name = name.ifEmpty { url },
                        url = url,
                        kind = kind,
                        deploymentMode = obj.optString("deployment_mode").takeIf { it.isNotBlank() },
                        serverVersion = obj.optString("server_version").takeIf { it.isNotBlank() },
                    ),
                )
            }
        }
        _workspaces.value = parsedWorkspaces

        val activeId = root.optString("active_workspace_id").takeIf { it.isNotBlank() }
        _activeWorkspaceId.value = when {
            activeId != null && parsedWorkspaces.any { it.id == activeId } -> activeId
            parsedWorkspaces.isNotEmpty() -> parsedWorkspaces.first().id
            else -> null
        }

        _onboardingCompleted.value = root.optBoolean("onboarding_completed", false)

        val settingsObj = root.optJSONObject("settings")
        if (settingsObj != null) {
            val defaultCloud = ServerDiscovery.normalizeServerUrl(
                settingsObj.optString("default_cloud_url", DEFAULT_CLOUD_URL),
            ) ?: DEFAULT_CLOUD_URL
            _settings.value = AndroidSettings(
                defaultCloudUrl = defaultCloud,
                syncIntervalMinutes = settingsObj.optInt("sync_interval_minutes", 15).coerceAtLeast(0),
                wifiOnlySync = settingsObj.optBoolean("wifi_only_sync", false),
            )
        }

        val parsedCerts = mutableListOf<TrustedCertPin>()
        val certArr = root.optJSONArray("trusted_certs")
        if (certArr != null) {
            for (i in 0 until certArr.length()) {
                val obj = certArr.optJSONObject(i) ?: continue
                val hostPort = normalizeHostPort(obj.optString("host_port"))
                val fp = normalizeFingerprint(obj.optString("fingerprint_sha256"))
                val added = obj.optLong("added_at_epoch_ms", 0L)
                if (hostPort.isNotEmpty() && fp.isNotEmpty()) {
                    parsedCerts.add(
                        TrustedCertPin(
                            hostPort = hostPort,
                            fingerprintSha256 = fp,
                            addedAtEpochMs = added,
                        ),
                    )
                }
            }
        }
        _trustedCerts.value = parsedCerts
    }

    companion object {
        const val CLOUD_WORKSPACE_ID = "bryfo-cloud"
        const val LOCAL_WORKSPACE_ID = "bryfo-local"
        const val DEFAULT_CLOUD_URL = "https://app.bryfo.com"

        /**
         * Creates an in-memory [WorkspaceStore] suitable for pure JVM unit tests.
         */
        fun createInMemory(
            initialJson: String? = null,
            nowMs: () -> Long = { System.currentTimeMillis() },
            onSave: ((String) -> Unit)? = null,
        ): WorkspaceStore {
            var backing: String? = initialJson
            return WorkspaceStore(
                loadRaw = { backing },
                saveRaw = {
                    backing = it
                    onSave?.invoke(it)
                },
                nowMs = nowMs,
            )
        }

        internal fun normalizeHostPort(raw: String): String =
            raw.trim().lowercase(Locale.US)

        internal fun normalizeFingerprint(raw: String): String {
            val hex = raw.trim().replace(":", "").replace(" ", "").uppercase(Locale.US)
            if (hex.length != 64 || !hex.all { it in '0'..'9' || it in 'A'..'F' }) {
                return ""
            }
            return hex.chunked(2).joinToString(":")
        }
    }
}
