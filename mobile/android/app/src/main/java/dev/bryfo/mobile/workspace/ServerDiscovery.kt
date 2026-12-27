package dev.bryfo.mobile.workspace

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.net.URI
import java.util.Locale
import java.util.concurrent.TimeUnit

object ServerDiscovery {

    /**
     * Strictly normalizes a Bryfo server URL.
     * Accepts only explicit `http://` or `https://` URLs with a valid host and no embedded
     * userinfo, query, or fragment. Rejects `file://`, `javascript:`, `//`, etc.
     * Strips trailing slashes and omits default ports (:80 / :443).
     */
    fun normalizeServerUrl(raw: String): String? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty() || trimmed.startsWith("//")) return null

        val lower = trimmed.lowercase(Locale.US)
        if (!lower.startsWith("http://") && !lower.startsWith("https://")) {
            return null
        }

        val uri = try {
            URI(trimmed)
        } catch (_: Exception) {
            return null
        }

        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (uri.rawUserInfo != null || uri.rawQuery != null || uri.rawFragment != null) {
            return null
        }

        val host = uri.host?.lowercase(Locale.US)?.takeIf { it.isNotBlank() } ?: return null
        val port = uri.port
        if (port != -1 && port !in 1..65535) return null

        val formattedHost = if (host.contains(":") && !host.startsWith("[")) "[$host]" else host
        val isDefaultPort = (scheme == "http" && port == 80) || (scheme == "https" && port == 443)
        val authority = if (port == -1 || isDefaultPort) formattedHost else "$formattedHost:$port"

        val path = uri.rawPath.orEmpty().trimEnd('/')
        return "$scheme://$authority$path"
    }

    /**
     * Returns canonical `scheme://host:port` key used for duplicate-origin checks.
     */
    fun originKey(url: String): String? {
        val normalized = normalizeServerUrl(url) ?: return null
        val uri = runCatching { URI(normalized) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        val host = uri.host?.lowercase(Locale.US) ?: return null
        val formattedHost = if (host.contains(":") && !host.startsWith("[")) "[$host]" else host
        val port = when {
            uri.port in 1..65535 -> uri.port
            scheme == "https" -> 443
            else -> 80
        }
        return "$scheme://$formattedHost:$port"
    }

    /**
     * Returns canonical lowercase `host:port` string (e.g. `mail.example.com:443`).
     */
    fun hostPortOf(url: String): String? {
        val normalized = normalizeServerUrl(url) ?: return null
        val uri = runCatching { URI(normalized) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        val host = uri.host?.lowercase(Locale.US) ?: return null
        val formattedHost = if (host.contains(":") && !host.startsWith("[")) "[$host]" else host
        val port = when {
            uri.port in 1..65535 -> uri.port
            scheme == "https" -> 443
            else -> 80
        }
        return "$formattedHost:$port"
    }

    /**
     * Probes `<normalizedUrl>/api/v1/auth/providers` to verify the target is a Bryfo server.
     */
    suspend fun discover(
        rawUrl: String,
        certPinTrust: CertPinTrust? = null,
    ): DiscoveryResult = withContext(Dispatchers.IO) {
        val normalized = normalizeServerUrl(rawUrl)
            ?: return@withContext DiscoveryResult(
                ok = false,
                normalizedUrl = rawUrl.trim(),
                error = "Invalid server URL. Only http:// and https:// URLs are supported.",
            )

        val hostPort = hostPortOf(normalized)
        val client = certPinTrust?.buildOkHttpClient(
            allowPinnedForHostPort = hostPort,
            connectTimeoutSec = 10,
            readTimeoutSec = 15,
        ) ?: OkHttpClient.Builder()
            .connectTimeout(10, TimeUnit.SECONDS)
            .readTimeout(15, TimeUnit.SECONDS)
            .followSslRedirects(false)
            .build()

        val request = Request.Builder()
            .url("$normalized/api/v1/auth/providers")
            .header("Accept", "application/json")
            .get()
            .build()

        try {
            client.newCall(request).execute().use { response ->
                val bodyStr = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    return@withContext DiscoveryResult(
                        ok = false,
                        normalizedUrl = normalized,
                        error = "Server returned HTTP ${response.code}",
                    )
                }

                val json = try {
                    JSONObject(bodyStr)
                } catch (_: Exception) {
                    return@withContext DiscoveryResult(
                        ok = false,
                        normalizedUrl = normalized,
                        error = "Endpoint did not return valid JSON",
                    )
                }

                val hasBryfoSignature = json.has("deployment_mode") ||
                    json.has("site_name") ||
                    json.has("server_version")
                if (!hasBryfoSignature) {
                    return@withContext DiscoveryResult(
                        ok = false,
                        normalizedUrl = normalized,
                        error = "Server does not appear to be a Bryfo instance",
                    )
                }

                DiscoveryResult(
                    ok = true,
                    normalizedUrl = normalized,
                    siteName = json.optString("site_name").takeIf { it.isNotBlank() },
                    deploymentMode = json.optString("deployment_mode").takeIf { it.isNotBlank() },
                    serverVersion = json.optString("server_version").takeIf { it.isNotBlank() },
                )
            }
        } catch (e: Exception) {
            DiscoveryResult(
                ok = false,
                normalizedUrl = normalized,
                error = e.message ?: e.javaClass.simpleName,
            )
        }
    }
}
