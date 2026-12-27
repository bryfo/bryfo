package dev.bryfo.mobile.webview

import java.net.URI
import java.net.URISyntaxException
import java.util.Locale

enum class NavDecision {
    ALLOW_INTERNAL,
    OPEN_EXTERNAL,
    BLOCK,
}

data class ParsedOrigin(
    val scheme: String,
    val host: String,
    val port: Int,
    val normalizedOrigin: String,
)

/**
 * Pure Kotlin navigation and URL security guard with 1:1 parity to Desktop navigationGuard.ts.
 * Kept free of Android framework dependencies for fast JVM unit testing.
 */
object NavigationGuard {
    private val BLOCKED_SCHEMES = setOf(
        "file",
        "content",
        "javascript",
        "data",
        "blob",
        "intent",
        "vbscript",
    )

    private val SCHEME_REGEX = Regex("^([a-zA-Z][a-zA-Z0-9+.-]*):")

    fun classifyNavigation(targetUrl: String, workspaceOriginUrl: String): NavDecision {
        val trimmed = targetUrl.trim()
        if (trimmed.isEmpty() || containsControlChars(trimmed)) {
            return NavDecision.BLOCK
        }

        if (trimmed.equals("about:blank", ignoreCase = true)) {
            return NavDecision.ALLOW_INTERNAL
        }

        // Block protocol-relative URLs and backslash smuggling (e.g. //evil.example, /\evil.example).
        if (isProtocolRelativeOrBackslashPrefixed(trimmed)) {
            return NavDecision.BLOCK
        }

        val scheme = extractScheme(trimmed) ?: return NavDecision.BLOCK
        if (scheme in BLOCKED_SCHEMES) {
            return NavDecision.BLOCK
        }

        if (scheme == "mailto" || scheme == "tel") {
            return if (hasNonEmptySchemeBody(trimmed, scheme)) {
                NavDecision.OPEN_EXTERNAL
            } else {
                NavDecision.BLOCK
            }
        }

        if (scheme != "http" && scheme != "https") {
            return NavDecision.BLOCK
        }

        val wsOrigin = parseOrigin(workspaceOriginUrl) ?: return NavDecision.BLOCK
        val targetOrigin = parseOrigin(trimmed) ?: return NavDecision.BLOCK

        if (
            targetOrigin.scheme == wsOrigin.scheme &&
            targetOrigin.host == wsOrigin.host &&
            targetOrigin.port == wsOrigin.port
        ) {
            return NavDecision.ALLOW_INTERNAL
        }

        return NavDecision.OPEN_EXTERNAL
    }

    /**
     * Resolves a relative path strictly against the workspace origin.
     * Rejects protocol-relative URLs, backslashes in path, absolute URLs, and cross-origin escapes.
     */
    fun resolveSameOriginPath(workspaceOriginUrl: String, relativePath: String?): String {
        val wsOrigin = parseOrigin(workspaceOriginUrl)
            ?: throw IllegalArgumentException("Invalid workspace origin URL")

        if (relativePath.isNullOrBlank()) {
            return "${wsOrigin.normalizedOrigin}/"
        }

        val candidate = relativePath.trim()
        if (containsControlChars(candidate)) {
            throw IllegalArgumentException("Relative path contains control characters")
        }

        if (!candidate.startsWith("/") || candidate.startsWith("//") || candidate.startsWith("/\\")) {
            throw IllegalArgumentException("Path must start with a single '/'")
        }

        if (candidate.replace('\\', '/').startsWith("//")) {
            throw IllegalArgumentException("Protocol-relative path is forbidden")
        }

        val pathEndIndex = candidate.indexOfAny(charArrayOf('?', '#')).let {
            if (it >= 0) it else candidate.length
        }
        if (candidate.substring(0, pathEndIndex).contains('\\')) {
            throw IllegalArgumentException("Backslash in path is forbidden")
        }

        val resolved = try {
            URI(wsOrigin.normalizedOrigin).resolve(candidate)
        } catch (e: URISyntaxException) {
            throw IllegalArgumentException("Malformed relative path", e)
        }

        val resolvedStr = resolved.toString()
        val resolvedOrigin = parseOrigin(resolvedStr)
            ?: throw IllegalArgumentException("Resolved URL has invalid origin")

        if (
            resolvedOrigin.scheme != wsOrigin.scheme ||
            resolvedOrigin.host != wsOrigin.host ||
            resolvedOrigin.port != wsOrigin.port
        ) {
            throw IllegalArgumentException("Resolved URL escapes workspace origin")
        }

        return resolvedStr
    }

    /**
     * Validates URLs allowed to open externally in the OS browser/handlers (`https:`, `http:`, `mailto:`, `tel:`).
     */
    fun isAllowedExternalUrl(rawUrl: String): Boolean {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty() || containsControlChars(trimmed) || isProtocolRelativeOrBackslashPrefixed(trimmed)) {
            return false
        }

        val scheme = extractScheme(trimmed) ?: return false
        return when (scheme) {
            "http", "https" -> parseOrigin(trimmed) != null
            "mailto", "tel" -> hasNonEmptySchemeBody(trimmed, scheme)
            else -> false
        }
    }

    /**
     * Strictly allows only `http:` and `https:` URLs (used for mail OAuth authorization endpoints).
     */
    fun isAllowedHttpUrl(rawUrl: String): Boolean {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty() || containsControlChars(trimmed) || isProtocolRelativeOrBackslashPrefixed(trimmed)) {
            return false
        }
        val scheme = extractScheme(trimmed) ?: return false
        if (scheme != "http" && scheme != "https") return false
        return parseOrigin(trimmed) != null
    }

    fun normalizeOrigin(rawUrl: String): String? = parseOrigin(rawUrl)?.normalizedOrigin

    fun extractHostPort(rawUrl: String): String? {
        val origin = parseOrigin(rawUrl) ?: return null
        return "${origin.host}:${origin.port}"
    }

    fun parseOrigin(rawUrl: String): ParsedOrigin? {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty() || containsControlChars(trimmed) || isProtocolRelativeOrBackslashPrefixed(trimmed)) {
            return null
        }

        val scheme = extractScheme(trimmed) ?: return null
        if (scheme != "http" && scheme != "https") return null

        val prefix = "$scheme://"
        if (trimmed.length <= prefix.length || !trimmed.startsWith(prefix, ignoreCase = true)) {
            return null
        }

        val rest = trimmed.substring(prefix.length)
        val authorityEnd = rest.indexOfAny(charArrayOf('/', '?', '#')).let {
            if (it >= 0) it else rest.length
        }
        val authority = rest.substring(0, authorityEnd)
        if (authority.isEmpty() || authority.contains('\\') || authority.any { it.isWhitespace() }) {
            return null
        }

        // Per RFC 3986 / WHATWG URL, host follows the final '@' if userinfo is present.
        val hostPortSegment = authority.substringAfterLast('@')
        if (hostPortSegment.isEmpty()) return null

        val host: String
        val explicitPort: Int?

        if (hostPortSegment.startsWith("[")) {
            val closeBracket = hostPortSegment.indexOf(']')
            if (closeBracket <= 1) return null
            host = hostPortSegment.substring(0, closeBracket + 1).lowercase(Locale.ROOT)
            val afterBracket = hostPortSegment.substring(closeBracket + 1)
            explicitPort = when {
                afterBracket.isEmpty() -> null
                afterBracket.startsWith(":") -> parsePort(afterBracket.substring(1)) ?: return null
                else -> return null
            }
            // Reject malformed characters inside IPv6 literal.
            val inner = host.substring(1, host.length - 1)
            if (!inner.all { it.isDigit() || it in 'a'..'f' || it == ':' || it == '.' }) {
                return null
            }
        } else {
            val colonIndex = hostPortSegment.indexOf(':')
            if (colonIndex >= 0) {
                if (hostPortSegment.indexOf(':', colonIndex + 1) >= 0) {
                    return null // Unbracketed IPv6 or malformed port separator.
                }
                host = hostPortSegment.substring(0, colonIndex).lowercase(Locale.ROOT)
                val portStr = hostPortSegment.substring(colonIndex + 1)
                explicitPort = if (portStr.isEmpty()) null else parsePort(portStr) ?: return null
            } else {
                host = hostPortSegment.lowercase(Locale.ROOT)
                explicitPort = null
            }
            if (host.isEmpty() || host.contains('[') || host.contains(']')) {
                return null
            }
            if (!host.all { it.isLetterOrDigit() || it == '.' || it == '-' || it == '_' }) {
                return null
            }
        }

        val defaultPort = if (scheme == "https") 443 else 80
        val port = explicitPort ?: defaultPort
        val normalizedOrigin = if (port == defaultPort) {
            "$scheme://$host"
        } else {
            "$scheme://$host:$port"
        }

        return ParsedOrigin(
            scheme = scheme,
            host = host,
            port = port,
            normalizedOrigin = normalizedOrigin,
        )
    }

    private fun parsePort(portStr: String): Int? {
        if (portStr.isEmpty() || !portStr.all { it.isDigit() }) return null
        val port = portStr.toIntOrNull() ?: return null
        return if (port in 1..65535) port else null
    }

    private fun extractScheme(url: String): String? {
        val match = SCHEME_REGEX.find(url) ?: return null
        return match.groupValues[1].lowercase(Locale.ROOT)
    }

    private fun hasNonEmptySchemeBody(url: String, scheme: String): Boolean {
        val body = url.substring(scheme.length + 1).trim()
        return body.isNotEmpty()
    }

    private fun isProtocolRelativeOrBackslashPrefixed(url: String): Boolean {
        return url.startsWith("//") || url.startsWith("/\\") || url.startsWith("\\")
    }

    private fun containsControlChars(value: String): Boolean {
        return value.any { it.code < 0x20 || it.code == 0x7F }
    }
}
