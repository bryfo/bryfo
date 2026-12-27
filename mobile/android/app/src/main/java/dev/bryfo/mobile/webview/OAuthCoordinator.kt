package dev.bryfo.mobile.webview

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import dev.bryfo.mobile.workspace.WorkspaceConfig
import java.net.URI
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

data class OAuthCallbackResult(
    val workspaceId: String,
    val payloadJson: String,
)

data class ParsedDeepLink(
    val kind: String,
    val ticket: String? = null,
    val state: String? = null,
    val provider: String? = null,
    val status: String? = null,
    val error: String? = null,
)

private data class PendingOAuthFlow(
    val flowId: String,
    val workspaceId: String,
    val kind: String,
    val provider: String?,
    val codeVerifier: String?,
    val createdAtMs: Long,
    val expiresAtMs: Long,
)

/**
 * Pure Kotlin state store for pending OAuth flows (zero Android framework dependencies).
 */
internal class OAuthFlowStore {
    private val pendingFlows = ConcurrentHashMap<String, PendingOAuthFlow>()

    fun clearWorkspace(workspaceId: String) {
        pendingFlows.entries.removeIf { it.value.workspaceId == workspaceId }
    }

    fun prepareOAuthUrl(
        workspaceId: String,
        workspaceOrigin: String,
        kind: String,
        provider: String?,
        authUrl: String?,
        startPath: String?,
        nowMs: Long = System.currentTimeMillis(),
    ): String {
        pruneExpired(nowMs)
        val normalizedKind = kind.trim().lowercase(Locale.ROOT)

        return when (normalizedKind) {
            "oidc" -> {
                val verifier = OAuthCoordinator.generateCodeVerifier()
                val challenge = OAuthCoordinator.computeCodeChallengeS256(verifier)
                val target = OAuthCoordinator.buildOidcStartUrl(workspaceOrigin, startPath, challenge)
                val flowId = "oidc:$workspaceId"
                pendingFlows[flowId] = PendingOAuthFlow(
                    flowId = flowId,
                    workspaceId = workspaceId,
                    kind = "oidc",
                    provider = null,
                    codeVerifier = verifier,
                    createdAtMs = nowMs,
                    expiresAtMs = nowMs + OAuthCoordinator.PENDING_OAUTH_TTL_MS,
                )
                target
            }

            "mail" -> {
                val candidate = authUrl?.trim().orEmpty()
                if (candidate.isEmpty() || !NavigationGuard.isAllowedHttpUrl(candidate)) {
                    throw IllegalArgumentException("Invalid external OAuth URL")
                }
                val cleanProvider = provider?.trim()?.ifEmpty { null }
                val providerKey = cleanProvider?.lowercase(Locale.ROOT) ?: "default"
                val flowId = "mail:$workspaceId:$providerKey"
                pendingFlows[flowId] = PendingOAuthFlow(
                    flowId = flowId,
                    workspaceId = workspaceId,
                    kind = "mail",
                    provider = cleanProvider,
                    codeVerifier = null,
                    createdAtMs = nowMs,
                    expiresAtMs = nowMs + OAuthCoordinator.PENDING_OAUTH_TTL_MS,
                )
                candidate
            }

            else -> throw IllegalArgumentException("Unsupported OAuth kind: $kind")
        }
    }

    fun resolveDeepLink(
        rawUrl: String,
        nowMs: Long = System.currentTimeMillis(),
    ): OAuthCallbackResult? {
        val parsed = OAuthCoordinator.parseDeepLink(rawUrl) ?: return null
        pruneExpired(nowMs)

        var best: PendingOAuthFlow? = null
        for (flow in pendingFlows.values) {
            if (flow.kind != parsed.kind) continue
            if (
                parsed.kind == "mail" &&
                parsed.provider != null &&
                flow.provider != null &&
                !flow.provider.equals(parsed.provider, ignoreCase = true)
            ) {
                continue
            }
            if (best == null || flow.createdAtMs >= best.createdAtMs) {
                best = flow
            }
        }

        // Fallback for mail OAuth if callback provider label differs from stored label.
        if (best == null && parsed.kind == "mail") {
            for (flow in pendingFlows.values) {
                if (flow.kind != "mail") continue
                if (best == null || flow.createdAtMs >= best.createdAtMs) {
                    best = flow
                }
            }
        }

        val matched = best ?: return null
        // Atomic single-use consumption.
        if (!pendingFlows.remove(matched.flowId, matched)) {
            return null
        }

        val payloadJson = if (parsed.kind == "oidc") {
            OAuthCoordinator.buildJsonObject(
                "kind" to "oidc",
                "ticket" to parsed.ticket,
                "state" to parsed.state,
                "codeVerifier" to matched.codeVerifier,
                "error" to parsed.error,
            )
        } else {
            OAuthCoordinator.buildJsonObject(
                "kind" to "mail",
                "provider" to (parsed.provider ?: matched.provider),
                "status" to parsed.status,
                "error" to parsed.error,
            )
        }

        return OAuthCallbackResult(
            workspaceId = matched.workspaceId,
            payloadJson = payloadJson,
        )
    }

    private fun pruneExpired(nowMs: Long) {
        pendingFlows.entries.removeIf { nowMs > it.value.expiresAtMs }
    }
}

/**
 * Coordinates external OAuth/OIDC flows via Chrome Custom Tabs with PKCE (S256)
 * and resolves `bryfo://` deep-link callbacks back to the initiating workspace.
 */
class OAuthCoordinator(private val context: Context) {
    private val flowStore = OAuthFlowStore()

    fun startOAuth(
        workspace: WorkspaceConfig,
        kind: String,
        provider: String?,
        authUrl: String?,
        startPath: String?,
    ) {
        val targetUrl = flowStore.prepareOAuthUrl(
            workspaceId = workspace.id,
            workspaceOrigin = workspace.url,
            kind = kind,
            provider = provider,
            authUrl = authUrl,
            startPath = startPath,
        )
        launchExternalBrowser(targetUrl)
    }

    fun handleDeepLink(uri: Uri): OAuthCallbackResult? {
        return flowStore.resolveDeepLink(uri.toString())
    }

    fun clearWorkspace(workspaceId: String) {
        flowStore.clearWorkspace(workspaceId)
    }

    internal fun prepareOAuthUrl(
        workspaceId: String,
        workspaceOrigin: String,
        kind: String,
        provider: String?,
        authUrl: String?,
        startPath: String?,
        nowMs: Long = System.currentTimeMillis(),
    ): String = flowStore.prepareOAuthUrl(
        workspaceId = workspaceId,
        workspaceOrigin = workspaceOrigin,
        kind = kind,
        provider = provider,
        authUrl = authUrl,
        startPath = startPath,
        nowMs = nowMs,
    )

    internal fun resolveDeepLink(
        rawUrl: String,
        nowMs: Long = System.currentTimeMillis(),
    ): OAuthCallbackResult? = flowStore.resolveDeepLink(rawUrl, nowMs)

    private fun launchExternalBrowser(url: String) {
        val uri = Uri.parse(url)
        try {
            val customTabsIntent = CustomTabsIntent.Builder().build()
            if (context !is Activity) {
                customTabsIntent.intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            customTabsIntent.launchUrl(context, uri)
            return
        } catch (_: ActivityNotFoundException) {
            // Fall through to standard browser view intent.
        } catch (_: Exception) {
            // Fall through to standard browser view intent.
        }

        val fallback = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            if (context !is Activity) {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
        }
        context.startActivity(fallback)
    }

    companion object {
        const val PENDING_OAUTH_TTL_MS = 10L * 60L * 1000L
        private const val DEFAULT_OIDC_START_PATH = "/api/v1/auth/oidc/start"
        private const val PKCE_RANDOM_BYTES = 48 // 64 base64url chars (RFC 7636 requires 43..128)
        private val CODE_VERIFIER_REGEX = Regex("^[A-Za-z0-9\\-._~]{43,128}$")
        private val secureRandom = SecureRandom()

        fun generateCodeVerifier(random: SecureRandom = secureRandom): String {
            val bytes = ByteArray(PKCE_RANDOM_BYTES)
            random.nextBytes(bytes)
            return Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)
        }

        fun computeCodeChallengeS256(verifier: String): String {
            require(CODE_VERIFIER_REGEX.matches(verifier)) {
                "PKCE code_verifier must be 43..128 RFC 7636 unreserved characters"
            }
            val digest = MessageDigest.getInstance("SHA-256")
                .digest(verifier.toByteArray(StandardCharsets.US_ASCII))
            return Base64.getUrlEncoder().withoutPadding().encodeToString(digest)
        }

        fun buildOidcStartUrl(
            workspaceOrigin: String,
            startPath: String?,
            codeChallenge: String,
        ): String {
            val safePath = startPath?.trim()?.ifEmpty { null } ?: DEFAULT_OIDC_START_PATH
            val resolved = NavigationGuard.resolveSameOriginPath(workspaceOrigin, safePath)
            val uri = URI(resolved)
            val existingParams = parseQueryParams(uri.rawQuery)
                .filterKeys { it != "client" && it != "code_challenge" && it != "code_challenge_method" }
                .toMutableMap()
            existingParams["client"] = "desktop"
            existingParams["code_challenge"] = codeChallenge
            existingParams["code_challenge_method"] = "S256"

            val queryString = existingParams.entries.joinToString("&") { (k, v) ->
                "${encodeQueryComponent(k)}=${encodeQueryComponent(v)}"
            }
            val baseWithoutQueryOrFragment = resolved
                .substringBefore('#')
                .substringBefore('?')
            return "$baseWithoutQueryOrFragment?$queryString"
        }

        fun parseDeepLink(rawUrl: String): ParsedDeepLink? {
            val trimmed = rawUrl.trim()
            if (trimmed.isEmpty() || trimmed.any { it.code < 0x20 || it.code == 0x7F }) {
                return null
            }

            val uri = try {
                URI(trimmed)
            } catch (_: Exception) {
                return null
            }

            val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return null
            if (scheme != "bryfo") return null

            val route = (uri.host ?: uri.rawPath?.trimStart('/')).orEmpty().lowercase(Locale.ROOT)
            val params = parseQueryParams(uri.rawQuery)

            return when (route) {
                "oidc-callback" -> {
                    val ticket = params["ticket"]?.trim()?.ifEmpty { null }
                    val state = params["state"]?.trim()?.ifEmpty { null }
                    val error = params["error"]?.trim()?.ifEmpty { null }
                    if (ticket == null && error == null) return null
                    ParsedDeepLink(
                        kind = "oidc",
                        ticket = ticket,
                        state = state,
                        error = error,
                    )
                }

                "oauth-done" -> {
                    val provider = params["provider"]?.trim()?.ifEmpty { null }
                    val statusRaw = params["status"]?.trim()?.lowercase(Locale.ROOT)
                    val error = params["error"]?.trim()?.ifEmpty { null }
                    val status = if (statusRaw == "ok" && error == null) "ok" else "error"
                    ParsedDeepLink(
                        kind = "mail",
                        provider = provider,
                        status = status,
                        error = error,
                    )
                }

                else -> null
            }
        }

        private fun parseQueryParams(rawQuery: String?): Map<String, String> {
            if (rawQuery.isNullOrEmpty()) return emptyMap()
            val result = LinkedHashMap<String, String>()
            for (pair in rawQuery.split('&')) {
                if (pair.isEmpty()) continue
                val eqIdx = pair.indexOf('=')
                val rawKey = if (eqIdx >= 0) pair.substring(0, eqIdx) else pair
                val rawVal = if (eqIdx >= 0) pair.substring(eqIdx + 1) else ""
                val key = decodeQueryComponent(rawKey)
                val value = decodeQueryComponent(rawVal)
                if (key.isNotEmpty()) {
                    result[key] = value
                }
            }
            return result
        }

        private fun encodeQueryComponent(value: String): String {
            return URLEncoder.encode(value, StandardCharsets.UTF_8.name())
        }

        private fun decodeQueryComponent(value: String): String {
            return try {
                URLDecoder.decode(value, StandardCharsets.UTF_8.name())
            } catch (_: IllegalArgumentException) {
                value
            }
        }

        internal fun buildJsonObject(vararg entries: Pair<String, String?>): String {
            val sb = StringBuilder("{")
            var first = true
            for ((key, value) in entries) {
                if (value == null) continue
                if (!first) sb.append(',')
                first = false
                sb.append('"').append(escapeJson(key)).append("\":\"").append(escapeJson(value)).append('"')
            }
            sb.append('}')
            return sb.toString()
        }

        private fun escapeJson(value: String): String {
            val sb = StringBuilder(value.length + 8)
            for (ch in value) {
                when (ch) {
                    '"' -> sb.append("\\\"")
                    '\\' -> sb.append("\\\\")
                    '\b' -> sb.append("\\b")
                    '\u000C' -> sb.append("\\f")
                    '\n' -> sb.append("\\n")
                    '\r' -> sb.append("\\r")
                    '\t' -> sb.append("\\t")
                    else -> if (ch.code < 0x20) {
                        sb.append(String.format(Locale.ROOT, "\\u%04x", ch.code))
                    } else {
                        sb.append(ch)
                    }
                }
            }
            return sb.toString()
        }
    }
}
