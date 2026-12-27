package dev.bryfo.mobile.migration

import dev.bryfo.mobile.workspace.WorkspaceConfig
import dev.bryfo.mobile.workspace.WorkspaceKind
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

class AndroidMigrationCoordinatorTest {

    private val servers = mutableListOf<MockWebServer>()
    private val tempDirs = mutableListOf<File>()

    @After
    fun tearDown() {
        servers.forEach { runCatching { it.shutdown() } }
        servers.clear()
        tempDirs.forEach { it.deleteRecursively() }
        tempDirs.clear()
    }

    private fun newTempDir(): File =
        Files.createTempDirectory("bryfo-android-migrate-test-").toFile().also { tempDirs.add(it) }

    private fun startServer(handler: (RecordedRequest) -> MockResponse): String {
        val server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = handler(request)
        }
        server.start()
        servers.add(server)
        return "http://127.0.0.1:${server.port}"
    }

    private fun jsonResponse(status: Int, body: String): MockResponse =
        MockResponse()
            .setResponseCode(status)
            .addHeader("Content-Type", "application/json")
            .setBody(body)

    private fun makeWorkspace(url: String) = WorkspaceConfig(
        id = "ws-src-1",
        name = "Bryfo Cloud",
        url = url,
        kind = WorkspaceKind.CLOUD,
    )

    private fun makeCoordinator(
        tempDir: File,
        cookie: String? = "src-session-abc",
    ) = AndroidMigrationCoordinator(
        context = null,
        certPinTrust = null,
        cookieReader = { cookie },
        tempDirOverride = tempDir,
        httpClientFactory = { OkHttpClient() },
    )

    private fun fakeBridge(
        localUrl: String,
        localSession: String = "bryfo_session=local-session-xyz; Path=/; HttpOnly; SameSite=Lax",
    ) =
        object : LocalEngineBridge {
            override suspend fun start() {}
            override suspend fun bootstrapSessionCookie(): Pair<String, String> = localUrl to localSession
        }

    @Test
    fun inspectSourceReadsProfileAndMapsFlags() = runBlocking {
        val seenCookie = AtomicReference<String?>()
        val sourceUrl = startServer { req ->
            if (req.method == "GET" && req.path == "/api/v1/auth/me") {
                seenCookie.set(req.getHeader("Cookie"))
                jsonResponse(
                    200,
                    """{"user":{"email":"alice@example.com","display_name":"Alice","totp_enabled":true,"has_password":true,"has_passkeys":true,"has_oidc":true}}""",
                )
            } else {
                jsonResponse(404, "{}")
            }
        }

        val coordinator = makeCoordinator(newTempDir(), cookie = "bryfo_session=src-token-123; theme=dark")
        val info = coordinator.inspectSource(makeWorkspace(sourceUrl))
        assertEquals("bryfo_session=src-token-123", seenCookie.get())
        assertTrue(info.loggedIn)
        assertEquals("alice@example.com", info.email)
        assertEquals("Alice", info.displayName)
        assertTrue(info.totpEnabled)
        assertTrue(info.hasPassword)
        assertTrue(info.hasPasskeys)
        assertTrue(info.hasOidc)
    }

    @Test
    fun inspectSourceRejectsRedirectSoCookieCannotLeak() = runBlocking {
        val sourceUrl = startServer {
            MockResponse()
                .setResponseCode(302)
                .addHeader("Location", "http://evil.example/api/v1/auth/me")
        }

        val info = makeCoordinator(newTempDir()).inspectSource(makeWorkspace(sourceUrl))
        assertFalse(info.loggedIn)
        assertNotNull(info.error)
        assertTrue(info.error!!.contains("redirect", ignoreCase = true))
    }

    @Test
    fun migrateToLocalStreamsDownloadAndMultipartUploadWithStepUp() = runBlocking {
        val payloadBytes = ByteArray(256 * 1024 + 17) { i -> ((i * 31) and 0xff).toByte() }
        val seenExportStepUp = AtomicReference<String?>()
        val seenExportBody = AtomicReference<String?>()
        val seenLocalStepUpHeader = AtomicReference<String?>()
        val seenRestoreOrigin = AtomicReference<String?>()
        val seenRestoreCookie = AtomicReference<String?>()
        val seenRestoreRaw = AtomicReference<ByteArray?>()

        val sourceUrl = startServer { req ->
            when {
                req.method == "POST" && req.path == "/api/v1/auth/step-up" -> {
                    jsonResponse(200, """{"token":"src-step-up-1"}""")
                }
                req.method == "POST" && req.path == "/api/v1/account/export" -> {
                    seenExportStepUp.set(req.getHeader("X-Bryfo-Step-Up"))
                    seenExportBody.set(req.body.readUtf8())
                    MockResponse()
                        .setResponseCode(200)
                        .addHeader("Content-Type", "application/zip")
                        .addHeader("X-Bryfo-Export-Omitted-Attachments", "3")
                        .setBody(Buffer().write(payloadBytes))
                }
                else -> jsonResponse(404, "{}")
            }
        }

        val localUrl = startServer { req ->
            when {
                req.method == "POST" && req.path == "/api/v1/auth/step-up" -> {
                    jsonResponse(200, """{"token":"local-step-up-9"}""")
                }
                req.method == "POST" && req.path == "/api/v1/account/restore" -> {
                    seenLocalStepUpHeader.set(req.getHeader("X-Bryfo-Step-Up"))
                    seenRestoreOrigin.set(req.getHeader("Origin"))
                    seenRestoreCookie.set(req.getHeader("Cookie"))
                    seenRestoreRaw.set(req.body.readByteArray())
                    jsonResponse(
                        200,
                        """
                        {
                          "result": {
                            "accounts_created": 2,
                            "accounts_updated": 1,
                            "accounts_credentials_restored": 2,
                            "auth_required_accounts": ["work@example.com"],
                            "labels_restored": 4,
                            "rules_restored": 2,
                            "templates_restored": 1,
                            "contacts_restored": 7,
                            "messages_imported": 42,
                            "messages_skipped": 3,
                            "messages_failed": 1,
                            "omitted_remote_attachments": 1,
                            "has_credentials_vault": true,
                            "credentials_unlocked": true
                          }
                        }
                        """.trimIndent(),
                    )
                }
                else -> jsonResponse(404, "{}")
            }
        }

        val tempDir = newTempDir()
        val phases = mutableListOf<String>()
        val coordinator = makeCoordinator(tempDir)

        val summary = coordinator.migrateToLocal(
            req = MigrationRequest(
                sourceWorkspace = makeWorkspace(sourceUrl),
                scope = "full",
                includeCredentials = true,
                stepUpPassword = "secret",
            ),
            localEngine = fakeBridge(localUrl),
            onProgress = { phases.add(it.phase) },
        )

        assertEquals("src-step-up-1", seenExportStepUp.get())
        val exportJson = SimpleJson.parseObject(seenExportBody.get().orEmpty())
        val passphrase = exportJson?.get("passphrase") as? String
        assertNotNull(passphrase)
        assertTrue("Expected 256-bit Base64URL passphrase (>= 43 chars)", passphrase!!.length >= 43)

        assertEquals("local-step-up-9", seenLocalStepUpHeader.get())
        assertEquals(localUrl, seenRestoreOrigin.get())
        assertEquals("bryfo_session=local-session-xyz", seenRestoreCookie.get())

        val multipartBytes = seenRestoreRaw.get()!!
        val multipartText = multipartBytes.toString(Charsets.ISO_8859_1)
        assertTrue(multipartText.contains("name=\"restore_mail\""))
        assertTrue(multipartText.contains("name=\"skip_credentials\""))
        assertTrue(multipartText.contains(passphrase))
        assertTrue(indexOfBytes(multipartBytes, payloadBytes) >= 0)

        assertEquals(3, summary.accountsRestored)
        assertEquals(2, summary.credentialsRestored)
        assertEquals(listOf("work@example.com"), summary.authRequiredAccounts)
        assertEquals(4, summary.labelsRestored)
        assertEquals(2, summary.rulesRestored)
        assertEquals(1, summary.templatesRestored)
        assertEquals(7, summary.contactsRestored)
        assertEquals(42, summary.messagesRestored)
        assertEquals(3, summary.messagesSkipped)
        assertEquals(1, summary.messagesFailed)
        assertEquals(3, summary.omittedRemoteAttachments)
        assertTrue(summary.hasCredentialsVault)
        assertTrue(summary.credentialsUnlocked)

        assertEquals("authenticating", phases.first())
        assertEquals("done", phases.last())
        assertFalse(coordinator.isRunning())
        assertEquals(0, tempDir.listFiles()?.size ?: 0)
    }

    @Test
    fun migrateToLocalFallsBackToLegacyGetOn405() = runBlocking {
        val legacyZip = "PK\u0003\u0004legacy-zip-data".toByteArray(Charsets.ISO_8859_1)
        val sawLegacyGet = AtomicBoolean(false)
        val sawSkipCredentials = AtomicBoolean(false)

        val sourceUrl = startServer { req ->
            when {
                req.method == "POST" && req.path == "/api/v1/auth/step-up" -> {
                    jsonResponse(200, """{"token":"src-step-up"}""")
                }
                req.method == "POST" && req.path == "/api/v1/account/export" -> {
                    jsonResponse(405, """{"error":"method not allowed"}""")
                }
                req.method == "GET" && req.path == "/api/v1/account/export?scope=config_only" -> {
                    sawLegacyGet.set(true)
                    MockResponse()
                        .setResponseCode(200)
                        .addHeader("Content-Type", "application/zip")
                        .setBody(Buffer().write(legacyZip))
                }
                else -> jsonResponse(404, "{}")
            }
        }

        val localUrl = startServer { req ->
            when {
                req.method == "POST" && req.path == "/api/v1/auth/step-up" -> {
                    jsonResponse(200, """{"token":"local-step-up"}""")
                }
                req.method == "POST" && req.path == "/api/v1/account/restore" -> {
                    val body = req.body.readByteArray().toString(Charsets.ISO_8859_1)
                    sawSkipCredentials.set(body.contains("name=\"skip_credentials\"") && body.contains("\r\n\r\ntrue\r\n"))
                    jsonResponse(200, """{"result":{"accounts_created":1,"messages_imported":0}}""")
                }
                else -> jsonResponse(404, "{}")
            }
        }

        val seenFallbackFlag = AtomicBoolean(false)
        val tempDir = newTempDir()
        val summary = makeCoordinator(tempDir).migrateToLocal(
            req = MigrationRequest(
                sourceWorkspace = makeWorkspace(sourceUrl),
                scope = "config_only",
                includeCredentials = true,
            ),
            localEngine = fakeBridge(localUrl),
            onProgress = { if (it.fallbackLegacyExport) seenFallbackFlag.set(true) },
        )

        assertTrue(sawLegacyGet.get())
        assertTrue(seenFallbackFlag.get())
        assertTrue(sawSkipCredentials.get())
        assertEquals(1, summary.accountsRestored)
        assertEquals(0, tempDir.listFiles()?.size ?: 0)
    }

    @Test
    fun cancelAbortsActiveDownloadAndDeletesTempFile() = runBlocking {
        val startedDownload = AtomicBoolean(false)
        val largeBody = ByteArray(1024 * 1024) { 0x42 }
        val sourceUrl = startServer { req ->
            when {
                req.method == "POST" && req.path == "/api/v1/auth/step-up" -> {
                    jsonResponse(200, """{"token":"src-step-up"}""")
                }
                req.method == "POST" && req.path == "/api/v1/account/export" -> {
                    startedDownload.set(true)
                    MockResponse()
                        .setResponseCode(200)
                        .addHeader("Content-Type", "application/zip")
                        .setBody(Buffer().write(largeBody))
                        .throttleBody(16 * 1024, 150, TimeUnit.MILLISECONDS)
                }
                else -> jsonResponse(404, "{}")
            }
        }

        val tempDir = newTempDir()
        val coordinator = makeCoordinator(tempDir)
        val job = async(Dispatchers.IO) {
            runCatching {
                coordinator.migrateToLocal(
                    req = MigrationRequest(makeWorkspace(sourceUrl), "full", false),
                    localEngine = fakeBridge("http://127.0.0.1:1"),
                    onProgress = {},
                )
            }
        }

        var waited = 0
        while (!startedDownload.get() && waited < 80) {
            delay(25)
            waited++
        }
        assertTrue("Expected download to start", startedDownload.get())
        delay(80)
        assertTrue(coordinator.cancel())

        val result = job.await()
        assertTrue(result.isFailure)
        assertFalse(coordinator.isRunning())
        assertEquals(0, tempDir.listFiles()?.size ?: 0)
    }

    @Test
    fun cleanupOrphanTempFilesDeletesOnlyMatchingArchives() {
        val tempDir = newTempDir()
        val orphan1 = File(tempDir, "bryfo-migrate-deadbeef.zip").apply { writeText("old1") }
        val orphan2 = File(tempDir, "bryfo-migrate-0123456789abcdef.zip").apply { writeText("old2") }
        val unrelated = File(tempDir, "keep-me.zip").apply { writeText("keep") }

        val removed = makeCoordinator(tempDir).cleanupOrphanTempFiles()
        assertEquals(2, removed)
        assertFalse(orphan1.exists())
        assertFalse(orphan2.exists())
        assertTrue(unrelated.exists())
        assertArrayEquals("keep".toByteArray(), unrelated.readBytes())
    }

    private fun indexOfBytes(haystack: ByteArray, needle: ByteArray): Int {
        if (needle.isEmpty() || needle.size > haystack.size) return -1
        val limit = haystack.size - needle.size
        outer@ for (i in 0..limit) {
            for (j in needle.indices) {
                if (haystack[i + j] != needle[j]) continue@outer
            }
            return i
        }
        return -1
    }
}
