package dev.bryfo.mobile.migration

import android.content.Context
import android.webkit.CookieManager
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.workspace.CertPinTrust
import dev.bryfo.mobile.workspace.WorkspaceConfig
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.BufferedSink
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.net.URI
import java.net.URLEncoder
import java.security.SecureRandom
import java.util.Base64
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

data class MigrationInspectResult(
    val loggedIn: Boolean,
    val email: String? = null,
    val displayName: String? = null,
    val totpEnabled: Boolean = false,
    val hasPassword: Boolean = false,
    val hasPasskeys: Boolean = false,
    val hasOidc: Boolean = false,
    val error: String? = null,
)

data class MigrationRequest(
    val sourceWorkspace: WorkspaceConfig,
    val scope: String,
    val includeCredentials: Boolean,
    val stepUpPassword: String = "",
    val stepUpTotp: String = "",
)

data class MigrationProgress(
    val phase: String,
    val message: String,
    val bytesTransferred: Long = 0,
    val fallbackLegacyExport: Boolean = false,
    val error: String? = null,
    val summary: MigrationSummary? = null,
)

data class MigrationSummary(
    val accountsRestored: Int = 0,
    val credentialsRestored: Int = 0,
    val authRequiredAccounts: List<String> = emptyList(),
    val labelsRestored: Int = 0,
    val rulesRestored: Int = 0,
    val templatesRestored: Int = 0,
    val contactsRestored: Int = 0,
    val messagesRestored: Int = 0,
    val messagesSkipped: Int = 0,
    val messagesFailed: Int = 0,
    val omittedRemoteAttachments: Int = 0,
    val hasCredentialsVault: Boolean = false,
    val credentialsUnlocked: Boolean = false,
)

/**
 * Lightweight bridge abstraction over [LocalEngineHost] so migration flows can
 * be verified end-to-end on pure JVM without booting an Android emulator.
 */
interface LocalEngineBridge {
    suspend fun start()
    suspend fun bootstrapSessionCookie(): Pair<String, String>
}

/**
 * Coordinates direct, native-only migration from a Cloud or Self-Hosted Bryfo
 * workspace into the embedded local SQLite engine without ever exposing source
 * session cookies or ephemeral export passphrases to WebView JavaScript.
 *
 * Parity with `desktop/src/main/migrationCoordinator.ts`:
 * - `followRedirects(false)` on all source requests to prevent cookie leakage.
 * - Ephemeral 256-bit Base64URL passphrase when `includeCredentials` is enabled.
 * - Legacy `GET /api/v1/account/export?scope=...` fallback on HTTP `404`/`405`.
 * - Fixed 64 KiB streaming download to private `cacheDir/migrate/bryfo-migrate-*.zip`.
 * - True O(1) RAM streaming `RequestBody` multipart upload into local `/api/v1/account/restore`.
 */
class AndroidMigrationCoordinator(
    private val context: Context? = null,
    private val certPinTrust: CertPinTrust? = null,
    private val cookieReader: ((String) -> String?)? = null,
    private val tempDirOverride: File? = null,
    private val httpClientFactory: ((String?) -> OkHttpClient)? = null,
) {
    private val running = AtomicBoolean(false)
    private val cancelled = AtomicBoolean(false)
    private val activeCall = AtomicReference<Call?>(null)
    private val secureRandom = SecureRandom()

    fun isRunning(): Boolean = running.get()

    fun cancel(): Boolean {
        if (!running.get()) return false
        cancelled.set(true)
        activeCall.getAndSet(null)?.cancel()
        return true
    }

    fun cleanupOrphanTempFiles(): Int {
        val dir = resolveTempDirOrNull() ?: return 0
        if (!dir.exists() || !dir.isDirectory) return 0
        var removed = 0
        val children = dir.listFiles() ?: return 0
        for (file in children) {
            if (file.isFile && ORPHAN_TEMP_FILE_RE.matches(file.name)) {
                if (runCatching { file.delete() }.getOrDefault(false)) {
                    removed++
                }
            }
        }
        return removed
    }

    suspend fun inspectSource(ws: WorkspaceConfig): MigrationInspectResult =
        withContext(Dispatchers.IO) {
            val sourceOrigin = try {
                normalizeOrigin(ws.url)
            } catch (e: Exception) {
                return@withContext MigrationInspectResult(
                    loggedIn = false,
                    error = e.message ?: "Invalid workspace URL",
                )
            }

            val cookie = try {
                readBryfoSessionCookie(sourceOrigin)
            } catch (e: Exception) {
                return@withContext MigrationInspectResult(
                    loggedIn = false,
                    error = e.message ?: "Failed to inspect workspace session",
                )
            }

            if (cookie.isNullOrBlank()) {
                return@withContext MigrationInspectResult(loggedIn = false)
            }

            val client = buildClient(extractHostPort(sourceOrigin), readTimeoutSec = DEFAULT_TIMEOUT_SEC)
            val request = Request.Builder()
                .url("$sourceOrigin/api/v1/auth/me")
                .get()
                .header("Accept", "application/json")
                .header("Cookie", "bryfo_session=$cookie")
                .build()

            try {
                client.newCall(request).execute().use { res ->
                    if (isRedirectStatus(res.code)) {
                        return@withContext MigrationInspectResult(
                            loggedIn = false,
                            error = "Source workspace redirected unexpectedly while checking session",
                        )
                    }
                    if (res.code == 401 || res.code == 403) {
                        return@withContext MigrationInspectResult(loggedIn = false)
                    }
                    val rawBody = res.body?.string().orEmpty()
                    if (!res.isSuccessful) {
                        return@withContext MigrationInspectResult(
                            loggedIn = false,
                            error = parseApiError(rawBody, res.code, "Failed to read source workspace profile"),
                        )
                    }

                    val root = SimpleJson.parseObject(rawBody)
                    val user = root?.get("user") as? Map<*, *>
                    val email = user?.get("email") as? String
                    if (user == null || email.isNullOrBlank()) {
                        return@withContext MigrationInspectResult(
                            loggedIn = false,
                            error = "Source workspace returned an invalid profile response",
                        )
                    }

                    MigrationInspectResult(
                        loggedIn = true,
                        email = email,
                        displayName = user["display_name"] as? String,
                        totpEnabled = user["totp_enabled"] as? Boolean ?: false,
                        hasPassword = user["has_password"] as? Boolean ?: false,
                        hasPasskeys = user["has_passkeys"] as? Boolean ?: false,
                        hasOidc = user["has_oidc"] as? Boolean ?: false,
                    )
                }
            } catch (e: Exception) {
                MigrationInspectResult(
                    loggedIn = false,
                    error = e.message ?: "Failed to connect to source workspace",
                )
            }
        }

    suspend fun migrateToLocal(
        req: MigrationRequest,
        localEngine: LocalEngineHost,
        onProgress: (MigrationProgress) -> Unit,
    ): MigrationSummary {
        val bridge = object : LocalEngineBridge {
            override suspend fun start() {
                withContext(Dispatchers.IO) {
                    localEngine.start()
                }
            }

            override suspend fun bootstrapSessionCookie(): Pair<String, String> =
                withContext(Dispatchers.IO) {
                    localEngine.bootstrapSessionCookie()
                }
        }
        return migrateToLocal(req, bridge, onProgress)
    }

    suspend fun migrateToLocal(
        req: MigrationRequest,
        localEngine: LocalEngineBridge,
        onProgress: (MigrationProgress) -> Unit,
    ): MigrationSummary = withContext(Dispatchers.IO) {
        if (!running.compareAndSet(false, true)) {
            throw IllegalStateException("A migration is already in progress")
        }
        cancelled.set(false)

        val tempDir = ensurePrivateTempDir()
        val tempZipFile = File(tempDir, "bryfo-migrate-${randomHex(12)}.zip")
        var passphraseBytes: ByteArray? = null
        var ephemeralPassphrase = ""
        var bytesTransferred = 0L
        var fallbackLegacyExport = false
        var omittedRemoteAttachments = 0

        try {
            val sourceOrigin = normalizeOrigin(req.sourceWorkspace.url)
            if (req.scope != "config_only" && req.scope != "full") {
                throw IllegalArgumentException("Unsupported migration scope: ${req.scope}")
            }

            val sourceHostPort = extractHostPort(sourceOrigin)
            val sourceControlClient = buildClient(sourceHostPort, readTimeoutSec = DEFAULT_TIMEOUT_SEC)
            val sourceStreamClient = buildClient(sourceHostPort, readTimeoutSec = STREAM_READ_TIMEOUT_SEC)

            // Step A: Mint Step-Up token on source workspace.
            throwIfCancelled()
            onProgress(
                MigrationProgress(
                    phase = "authenticating",
                    message = "Verifying source workspace credentials...",
                ),
            )

            val sourceCookie = readBryfoSessionCookie(sourceOrigin)
            if (sourceCookie.isNullOrBlank()) {
                throw IOException("Source workspace is not signed in. Please sign in before migrating.")
            }

            val stepUpPayload = buildString {
                append("{\"password\":")
                append(SimpleJson.quote(req.stepUpPassword))
                append(",\"totp_code\":")
                append(SimpleJson.quote(req.stepUpTotp))
                append('}')
            }
            val stepUpRequest = Request.Builder()
                .url("$sourceOrigin/api/v1/auth/step-up")
                .post(stepUpPayload.toRequestBody(JSON_MEDIA_TYPE))
                .header("Accept", "application/json")
                .header("Origin", sourceOrigin)
                .header("Cookie", "bryfo_session=$sourceCookie")
                .build()

            val stepUpToken = executeTracked(sourceControlClient, stepUpRequest) { res ->
                if (isRedirectStatus(res.code)) {
                    throw IOException("Source workspace redirected unexpectedly during Step-Up verification")
                }
                val rawBody = res.body?.string().orEmpty()
                if (!res.isSuccessful) {
                    throw IOException(parseApiError(rawBody, res.code, "Step-Up verification failed"))
                }
                val token = (SimpleJson.parseObject(rawBody)?.get("token") as? String)?.trim().orEmpty()
                if (token.isEmpty()) {
                    throw IOException("Source workspace did not return a Step-Up token")
                }
                token
            }

            // Step B: Generate ephemeral 256-bit passphrase if credentials requested and stream export ZIP.
            throwIfCancelled()
            if (req.includeCredentials) {
                val rawSecret = ByteArray(32)
                secureRandom.nextBytes(rawSecret)
                passphraseBytes = rawSecret
                ephemeralPassphrase = Base64.getUrlEncoder().withoutPadding().encodeToString(rawSecret)
            }

            onProgress(
                MigrationProgress(
                    phase = "downloading",
                    message = "Exporting source workspace archive...",
                    bytesTransferred = 0L,
                ),
            )

            val exportPayload = buildString {
                append("{\"scope\":")
                append(SimpleJson.quote(req.scope))
                append(",\"include_credentials\":")
                append(req.includeCredentials)
                append(",\"passphrase\":")
                append(SimpleJson.quote(ephemeralPassphrase))
                append('}')
            }
            val exportPostRequest = Request.Builder()
                .url("$sourceOrigin/api/v1/account/export")
                .post(exportPayload.toRequestBody(JSON_MEDIA_TYPE))
                .header("X-Bryfo-Step-Up", stepUpToken)
                .header("Accept", "application/zip, application/json")
                .header("Origin", sourceOrigin)
                .header("Cookie", "bryfo_session=$sourceCookie")
                .build()

            val exportResult = executeTracked(sourceStreamClient, exportPostRequest) { postRes ->
                if (postRes.code == 404 || postRes.code == 405) {
                    null
                } else {
                    if (isRedirectStatus(postRes.code)) {
                        throw IOException("Source workspace redirected unexpectedly during archive export")
                    }
                    if (!postRes.isSuccessful) {
                        val errBody = postRes.body?.string().orEmpty()
                        throw IOException(
                            parseApiError(errBody, postRes.code, "Failed to export source workspace"),
                        )
                    }
                    val omitted = parseOmittedAttachmentsHeader(
                        postRes.header("X-Bryfo-Export-Omitted-Attachments"),
                    )
                    val transferred = streamResponseToPrivateFile(
                        response = postRes,
                        destFile = tempZipFile,
                        onBytes = { bytes ->
                            onProgress(
                                MigrationProgress(
                                    phase = "downloading",
                                    message = "Downloading workspace archive...",
                                    bytesTransferred = bytes,
                                    fallbackLegacyExport = false,
                                ),
                            )
                        },
                    )
                    omitted to transferred
                }
            }

            if (exportResult != null) {
                omittedRemoteAttachments = exportResult.first
                bytesTransferred = exportResult.second
            } else {
                passphraseBytes?.fill(0)
                passphraseBytes = null
                ephemeralPassphrase = ""
                fallbackLegacyExport = true

                onProgress(
                    MigrationProgress(
                        phase = "downloading",
                        message = "Falling back to legacy archive export...",
                        bytesTransferred = 0L,
                        fallbackLegacyExport = true,
                    ),
                )

                throwIfCancelled()
                val encodedScope = URLEncoder.encode(req.scope, Charsets.UTF_8.name())
                val legacyGetRequest = Request.Builder()
                    .url("$sourceOrigin/api/v1/account/export?scope=$encodedScope")
                    .get()
                    .header("X-Bryfo-Step-Up", stepUpToken)
                    .header("Accept", "application/zip, application/json")
                    .header("Cookie", "bryfo_session=$sourceCookie")
                    .build()

                val legacyResult = executeTracked(sourceStreamClient, legacyGetRequest) { legacyRes ->
                    if (isRedirectStatus(legacyRes.code)) {
                        throw IOException("Source workspace redirected unexpectedly during archive export")
                    }
                    if (!legacyRes.isSuccessful) {
                        val errBody = legacyRes.body?.string().orEmpty()
                        throw IOException(
                            parseApiError(errBody, legacyRes.code, "Failed to export source workspace"),
                        )
                    }
                    val omitted = parseOmittedAttachmentsHeader(
                        legacyRes.header("X-Bryfo-Export-Omitted-Attachments"),
                    )
                    val transferred = streamResponseToPrivateFile(
                        response = legacyRes,
                        destFile = tempZipFile,
                        onBytes = { bytes ->
                            onProgress(
                                MigrationProgress(
                                    phase = "downloading",
                                    message = "Downloading workspace archive...",
                                    bytesTransferred = bytes,
                                    fallbackLegacyExport = true,
                                ),
                            )
                        },
                    )
                    omitted to transferred
                }
                omittedRemoteAttachments = legacyResult.first
                bytesTransferred = legacyResult.second
            }

            // Step C: Ensure embedded local SQLite engine is running and bootstrap session cookie.
            throwIfCancelled()
            onProgress(
                MigrationProgress(
                    phase = "starting_local",
                    message = "Starting local SQLite engine...",
                    bytesTransferred = bytesTransferred,
                    fallbackLegacyExport = fallbackLegacyExport,
                ),
            )

            localEngine.start()
            val (localUrl, rawLocalCookie) = localEngine.bootstrapSessionCookie()
            val localOrigin = normalizeOrigin(localUrl)
            val localSessionId = extractBryfoSessionCookie(rawLocalCookie)
                ?: throw IOException("Local engine did not return a valid bryfo_session cookie")

            // Loopback local engine never uses a remote workspace certificate pin.
            val localControlClient = buildClient(allowPinnedForHostPort = null, readTimeoutSec = DEFAULT_TIMEOUT_SEC)
            val localUploadClient = buildClient(allowPinnedForHostPort = null, readTimeoutSec = STREAM_READ_TIMEOUT_SEC)

            val localStepUpRequest = Request.Builder()
                .url("$localOrigin/api/v1/auth/step-up")
                .post("{}".toRequestBody(JSON_MEDIA_TYPE))
                .header("Accept", "application/json")
                .header("Origin", localOrigin)
                .header("Cookie", "bryfo_session=$localSessionId")
                .build()

            val localStepUpToken = executeTracked(localControlClient, localStepUpRequest) { res ->
                val rawBody = res.body?.string().orEmpty()
                if (!res.isSuccessful) {
                    throw IOException(
                        parseApiError(rawBody, res.code, "Failed to obtain local Step-Up token"),
                    )
                }
                val token = (SimpleJson.parseObject(rawBody)?.get("token") as? String)?.trim().orEmpty()
                if (token.isEmpty()) {
                    throw IOException("Local engine did not return a Step-Up token")
                }
                token
            }

            // Step D: Stream archive directly into local engine with O(1) RAM MultipartBody.
            throwIfCancelled()
            onProgress(
                MigrationProgress(
                    phase = "restoring",
                    message = "Restoring workspace into local SQLite engine...",
                    bytesTransferred = bytesTransferred,
                    fallbackLegacyExport = fallbackLegacyExport,
                ),
            )

            val fileRequestBody = StreamingFileRequestBody(
                file = tempZipFile,
                mediaType = ZIP_MEDIA_TYPE,
                isCancelled = { cancelled.get() },
                onBytes = { uploaded ->
                    onProgress(
                        MigrationProgress(
                            phase = "restoring",
                            message = "Restoring workspace into local SQLite engine...",
                            bytesTransferred = uploaded,
                            fallbackLegacyExport = fallbackLegacyExport,
                        ),
                    )
                },
            )

            val multipartBuilder = MultipartBody.Builder()
                .setType(MultipartBody.FORM)
                .addFormDataPart("restore_config", "true")
                .addFormDataPart("restore_mail", if (req.scope == "full") "true" else "false")
            if (ephemeralPassphrase.isNotEmpty()) {
                multipartBuilder.addFormDataPart("passphrase", ephemeralPassphrase)
                multipartBuilder.addFormDataPart("skip_credentials", "false")
            } else {
                multipartBuilder.addFormDataPart("skip_credentials", "true")
            }
            multipartBuilder.addFormDataPart("file", "bryfo-migrate.zip", fileRequestBody)

            val restoreRequest = Request.Builder()
                .url("$localOrigin/api/v1/account/restore")
                .post(multipartBuilder.build())
                .header("Accept", "application/json")
                .header("Origin", localOrigin)
                .header("Cookie", "bryfo_session=$localSessionId")
                .header("X-Bryfo-Step-Up", localStepUpToken)
                .build()

            val summary = executeTracked(localUploadClient, restoreRequest) { res ->
                val rawBody = res.body?.string().orEmpty()
                if (!res.isSuccessful) {
                    throw IOException(
                        parseApiError(rawBody, res.code, "Failed to restore archive into local workspace"),
                    )
                }
                val root = SimpleJson.parseObject(rawBody)
                val resultMap = root?.get("result") as? Map<*, *>
                    ?: throw IOException("Local engine did not return a migration summary")
                parseMigrationSummary(resultMap, omittedRemoteAttachments)
            }

            onProgress(
                MigrationProgress(
                    phase = "done",
                    message = "Migration completed",
                    bytesTransferred = bytesTransferred,
                    fallbackLegacyExport = fallbackLegacyExport,
                    summary = summary,
                ),
            )
            summary
        } catch (e: CancellationException) {
            onProgress(
                MigrationProgress(
                    phase = "error",
                    message = "Migration cancelled",
                    bytesTransferred = bytesTransferred,
                    fallbackLegacyExport = fallbackLegacyExport,
                    error = "Migration cancelled",
                ),
            )
            throw e
        } catch (e: Exception) {
            val message = e.message?.takeIf { it.isNotBlank() } ?: "Migration failed"
            onProgress(
                MigrationProgress(
                    phase = "error",
                    message = message,
                    bytesTransferred = bytesTransferred,
                    fallbackLegacyExport = fallbackLegacyExport,
                    error = message,
                ),
            )
            throw e
        } finally {
            passphraseBytes?.fill(0)
            passphraseBytes = null
            ephemeralPassphrase = ""
            activeCall.set(null)
            runCatching {
                if (tempZipFile.exists()) tempZipFile.delete()
            }
            cancelled.set(false)
            running.set(false)
        }
    }

    private suspend fun <T> executeTracked(
        client: OkHttpClient,
        request: Request,
        block: suspend (Response) -> T,
    ): T {
        throwIfCancelled()
        val call = client.newCall(request)
        activeCall.set(call)
        if (cancelled.get()) {
            call.cancel()
            activeCall.compareAndSet(call, null)
            throw IOException("Migration cancelled")
        }
        return try {
            call.execute().use { response ->
                block(response)
            }
        } finally {
            activeCall.compareAndSet(call, null)
        }
    }

    private suspend fun throwIfCancelled() {
        currentCoroutineContext().ensureActive()
        if (cancelled.get()) {
            throw IOException("Migration cancelled")
        }
    }

    private suspend fun streamResponseToPrivateFile(
        response: Response,
        destFile: File,
        onBytes: (Long) -> Unit,
    ): Long {
        val body = response.body ?: return 0L
        val buffer = ByteArray(STREAM_BUFFER_BYTES)
        var totalBytes = 0L
        var lastEmitBytes = 0L
        var lastEmitMs = System.currentTimeMillis()

        body.byteStream().use { input ->
            FileOutputStream(destFile).use { output ->
                applyOwnerOnlyPermissions(destFile, isDirectory = false)
                while (true) {
                    throwIfCancelled()
                    val read = input.read(buffer)
                    if (read == -1) break
                    output.write(buffer, 0, read)
                    totalBytes += read
                    val now = System.currentTimeMillis()
                    if (totalBytes - lastEmitBytes >= PROGRESS_EMIT_INTERVAL_BYTES ||
                        now - lastEmitMs >= PROGRESS_EMIT_INTERVAL_MS
                    ) {
                        lastEmitBytes = totalBytes
                        lastEmitMs = now
                        onBytes(totalBytes)
                    }
                }
                output.flush()
            }
        }
        onBytes(totalBytes)
        return totalBytes
    }

    private fun buildClient(allowPinnedForHostPort: String?, readTimeoutSec: Long): OkHttpClient {
        val base = httpClientFactory?.invoke(allowPinnedForHostPort)
            ?: requireNotNull(certPinTrust) {
                "CertPinTrust is required when httpClientFactory is not provided"
            }.buildOkHttpClient(
                allowPinnedForHostPort = allowPinnedForHostPort,
                connectTimeoutSec = DEFAULT_CONNECT_TIMEOUT_SEC,
                readTimeoutSec = readTimeoutSec,
            )

        return base.newBuilder()
            .followRedirects(false)
            .followSslRedirects(false)
            .retryOnConnectionFailure(false)
            .build()
    }

    private fun readBryfoSessionCookie(origin: String): String? {
        val raw = cookieReader?.invoke(origin)
            ?: runCatching { CookieManager.getInstance().getCookie(origin) }.getOrNull()
        return extractBryfoSessionCookie(raw)
    }

    private fun resolveTempDirOrNull(): File? =
        tempDirOverride ?: context?.cacheDir?.let { File(it, "migrate") }

    private fun ensurePrivateTempDir(): File {
        val dir = resolveTempDirOrNull()
            ?: throw IllegalStateException("Android Context or tempDirOverride is required")
        if (!dir.exists() && !dir.mkdirs()) {
            throw IOException("Failed to create private migration temp directory")
        }
        applyOwnerOnlyPermissions(dir, isDirectory = true)
        return dir
    }

    private fun applyOwnerOnlyPermissions(file: File, isDirectory: Boolean) {
        runCatching {
            file.setReadable(false, false)
            file.setWritable(false, false)
            file.setExecutable(false, false)
            file.setReadable(true, true)
            file.setWritable(true, true)
            if (isDirectory) {
                file.setExecutable(true, true)
            }
        }
    }

    private fun randomHex(byteCount: Int): String {
        val bytes = ByteArray(byteCount)
        secureRandom.nextBytes(bytes)
        val hex = CharArray(bytes.size * 2)
        val digits = "0123456789abcdef"
        for (i in bytes.indices) {
            val v = bytes[i].toInt() and 0xff
            hex[i * 2] = digits[v ushr 4]
            hex[i * 2 + 1] = digits[v and 0x0f]
        }
        return String(hex)
    }

    private class StreamingFileRequestBody(
        private val file: File,
        private val mediaType: MediaType,
        private val isCancelled: () -> Boolean,
        private val onBytes: (Long) -> Unit,
    ) : RequestBody() {
        override fun contentType(): MediaType = mediaType
        override fun contentLength(): Long = file.length()
        override fun isOneShot(): Boolean = true

        override fun writeTo(sink: BufferedSink) {
            val buffer = ByteArray(STREAM_BUFFER_BYTES)
            var total = 0L
            var lastEmitBytes = 0L
            var lastEmitMs = System.currentTimeMillis()
            FileInputStream(file).use { input ->
                while (true) {
                    if (isCancelled()) {
                        throw IOException("Migration cancelled")
                    }
                    val read = input.read(buffer)
                    if (read == -1) break
                    sink.write(buffer, 0, read)
                    total += read
                    val now = System.currentTimeMillis()
                    if (total - lastEmitBytes >= PROGRESS_EMIT_INTERVAL_BYTES ||
                        now - lastEmitMs >= PROGRESS_EMIT_INTERVAL_MS
                    ) {
                        lastEmitBytes = total
                        lastEmitMs = now
                        onBytes(total)
                    }
                }
            }
            onBytes(total)
        }
    }

    companion object {
        private const val STREAM_BUFFER_BYTES = 64 * 1024
        private const val PROGRESS_EMIT_INTERVAL_BYTES = 128L * 1024L
        private const val PROGRESS_EMIT_INTERVAL_MS = 100L
        private const val DEFAULT_CONNECT_TIMEOUT_SEC = 15L
        private const val DEFAULT_TIMEOUT_SEC = 30L
        private const val STREAM_READ_TIMEOUT_SEC = 120L

        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
        private val ZIP_MEDIA_TYPE = "application/zip".toMediaType()
        private val ORPHAN_TEMP_FILE_RE = Regex("^bryfo-migrate-.*\\.zip$")

        internal fun normalizeOrigin(rawUrl: String): String {
            val uri = URI(rawUrl.trim())
            val scheme = uri.scheme?.lowercase()
            if (scheme != "http" && scheme != "https") {
                throw IllegalArgumentException("Only http:// and https:// workspace URLs are supported")
            }
            val host = uri.host ?: throw IllegalArgumentException("Workspace URL is missing host")
            val formattedHost = if (host.contains(':') && !host.startsWith('[')) "[$host]" else host
            val port = uri.port
            val includePort = port > 0 && !((scheme == "http" && port == 80) || (scheme == "https" && port == 443))
            return if (includePort) "$scheme://$formattedHost:$port" else "$scheme://$formattedHost"
        }

        internal fun extractHostPort(origin: String): String {
            val uri = URI(origin)
            val host = uri.host ?: return ""
            val port = if (uri.port > 0) uri.port else if (uri.scheme.equals("https", true)) 443 else 80
            return "$host:$port"
        }

        internal fun extractBryfoSessionCookie(raw: String?): String? {
            if (raw.isNullOrBlank()) return null
            val trimmed = raw.trim()
            if (!trimmed.contains('=')) {
                return trimmed.takeIf { it.isNotEmpty() }
            }
            for (part in trimmed.split(';')) {
                val eq = part.indexOf('=')
                if (eq <= 0) continue
                val name = part.substring(0, eq).trim()
                if (name == "bryfo_session") {
                    val value = part.substring(eq + 1).trim()
                    if (value.isNotEmpty()) return value
                }
            }
            return null
        }

        internal fun parseOmittedAttachmentsHeader(headerValue: String?): Int {
            val parsed = headerValue?.trim()?.toIntOrNull() ?: return 0
            return if (parsed > 0) parsed else 0
        }

        private fun isRedirectStatus(code: Int): Boolean = code in 300..399

        private fun parseApiError(rawBody: String, status: Int, fallback: String): String {
            val trimmed = rawBody.trim()
            if (trimmed.isEmpty()) return "$fallback (HTTP $status)"
            val obj = SimpleJson.parseObject(trimmed)
            if (obj != null) {
                val msg = (obj["error"] as? String)?.takeIf { it.isNotBlank() }
                    ?: (obj["message"] as? String)?.takeIf { it.isNotBlank() }
                val code = (obj["code"] as? String)?.takeIf { it.isNotBlank() }
                if (msg != null && code != null) return "$msg ($code)"
                if (msg != null) return msg
            }
            return "$fallback (HTTP $status)"
        }

        private fun parseMigrationSummary(
            map: Map<*, *>,
            headerOmittedAttachments: Int,
        ): MigrationSummary {
            val accountsRestored = if (map.containsKey("accounts_restored")) {
                asInt(map["accounts_restored"])
            } else {
                asInt(map["accounts_created"]) + asInt(map["accounts_updated"])
            }
            val credentialsRestored = if (map.containsKey("accounts_credentials_restored")) {
                asInt(map["accounts_credentials_restored"])
            } else {
                asInt(map["credentials_restored"])
            }
            val messagesRestored = if (map.containsKey("messages_imported")) {
                asInt(map["messages_imported"])
            } else {
                asInt(map["messages_restored"])
            }
            val authRequired = (map["auth_required_accounts"] as? List<*>)
                ?.mapNotNull { it as? String }
                .orEmpty()
            val bodyOmitted = asInt(map["omitted_remote_attachments"])

            return MigrationSummary(
                accountsRestored = accountsRestored,
                credentialsRestored = credentialsRestored,
                authRequiredAccounts = authRequired,
                labelsRestored = asInt(map["labels_restored"]),
                rulesRestored = asInt(map["rules_restored"]),
                templatesRestored = asInt(map["templates_restored"]),
                contactsRestored = asInt(map["contacts_restored"]),
                messagesRestored = messagesRestored,
                messagesSkipped = asInt(map["messages_skipped"]),
                messagesFailed = asInt(map["messages_failed"]),
                omittedRemoteAttachments = maxOf(bodyOmitted, headerOmittedAttachments),
                hasCredentialsVault = map["has_credentials_vault"] as? Boolean ?: false,
                credentialsUnlocked = map["credentials_unlocked"] as? Boolean ?: false,
            )
        }

        private fun asInt(value: Any?): Int = when (value) {
            is Number -> value.toInt()
            is String -> value.toIntOrNull() ?: 0
            else -> 0
        }
    }
}

/**
 * Compact RFC 8259 JSON codec avoiding Android `org.json` stubs so JVM tests run
 * directly with zero additional dependencies.
 */
internal object SimpleJson {

    fun quote(value: String): String {
        val sb = StringBuilder(value.length + 2)
        sb.append('"')
        for (ch in value) {
            when (ch) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\b' -> sb.append("\\b")
                '\u000C' -> sb.append("\\f")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                else -> if (ch < ' ') {
                    sb.append(String.format("\\u%04x", ch.code))
                } else {
                    sb.append(ch)
                }
            }
        }
        sb.append('"')
        return sb.toString()
    }

    fun parseObject(raw: String): Map<String, Any?>? {
        val parser = Parser(raw)
        parser.skipWs()
        val value = parser.readObject() ?: return null
        parser.skipWs()
        return if (parser.isEof()) value else null
    }

    private class Parser(private val src: String) {
        private var pos = 0

        fun isEof(): Boolean = pos >= src.length
        private fun peek(): Char? = if (pos < src.length) src[pos] else null

        fun skipWs() {
            while (pos < src.length) {
                when (src[pos]) {
                    ' ', '\t', '\r', '\n' -> pos++
                    else -> return
                }
            }
        }

        private fun consume(expected: Char): Boolean {
            if (peek() != expected) return false
            pos++
            return true
        }

        fun readValue(): Any? {
            skipWs()
            return when (val ch = peek()) {
                null -> null
                '"' -> readString()
                '{' -> readObject()
                '[' -> readArray()
                't' -> if (matchLiteral("true")) true else null
                'f' -> if (matchLiteral("false")) false else null
                'n' -> if (matchLiteral("null")) null else null
                else -> if (ch == '-' || ch in '0'..'9') readNumber() else null
            }
        }

        fun readObject(): Map<String, Any?>? {
            if (!consume('{')) return null
            val map = LinkedHashMap<String, Any?>()
            skipWs()
            if (consume('}')) return map

            while (true) {
                skipWs()
                val key = readString() ?: return null
                skipWs()
                if (!consume(':')) return null
                skipWs()
                val ch = peek() ?: return null
                val value = if (ch == 'n' && matchLiteral("null")) {
                    null
                } else {
                    readValue() ?: return null
                }
                map[key] = value
                skipWs()
                when (peek()) {
                    ',' -> pos++
                    '}' -> {
                        pos++
                        return map
                    }
                    else -> return null
                }
            }
        }

        private fun readArray(): List<Any?>? {
            if (!consume('[')) return null
            val list = ArrayList<Any?>()
            skipWs()
            if (consume(']')) return list

            while (true) {
                skipWs()
                val ch = peek() ?: return null
                val item = if (ch == 'n' && matchLiteral("null")) {
                    null
                } else {
                    readValue() ?: return null
                }
                list.add(item)
                skipWs()
                when (peek()) {
                    ',' -> pos++
                    ']' -> {
                        pos++
                        return list
                    }
                    else -> return null
                }
            }
        }

        private fun readString(): String? {
            if (!consume('"')) return null
            val sb = StringBuilder()
            while (pos < src.length) {
                val ch = src[pos++]
                when {
                    ch == '"' -> return sb.toString()
                    ch == '\\' -> {
                        if (pos >= src.length) return null
                        when (val esc = src[pos++]) {
                            '"', '\\', '/' -> sb.append(esc)
                            'b' -> sb.append('\b')
                            'f' -> sb.append('\u000C')
                            'n' -> sb.append('\n')
                            'r' -> sb.append('\r')
                            't' -> sb.append('\t')
                            'u' -> {
                                if (pos + 4 > src.length) return null
                                val code = src.substring(pos, pos + 4).toIntOrNull(16) ?: return null
                                sb.append(code.toChar())
                                pos += 4
                            }
                            else -> return null
                        }
                    }
                    ch < ' ' -> return null
                    else -> sb.append(ch)
                }
            }
            return null
        }

        private fun matchLiteral(literal: String): Boolean {
            if (!src.startsWith(literal, pos)) return false
            pos += literal.length
            return true
        }

        private fun readNumber(): Number? {
            val start = pos
            if (peek() == '-') pos++
            if (peek() == '0') {
                pos++
            } else {
                if (peek() !in '1'..'9') return null
                while (peek() in '0'..'9') pos++
            }
            var isFloating = false
            if (peek() == '.') {
                isFloating = true
                pos++
                if (peek() !in '0'..'9') return null
                while (peek() in '0'..'9') pos++
            }
            if (peek() == 'e' || peek() == 'E') {
                isFloating = true
                pos++
                if (peek() == '+' || peek() == '-') pos++
                if (peek() !in '0'..'9') return null
                while (peek() in '0'..'9') pos++
            }
            val token = src.substring(start, pos)
            return if (isFloating) token.toDoubleOrNull() else token.toLongOrNull() ?: token.toDoubleOrNull()
        }
    }
}
