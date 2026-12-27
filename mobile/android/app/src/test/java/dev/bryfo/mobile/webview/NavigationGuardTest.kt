package dev.bryfo.mobile.webview

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NavigationGuardTest {
    private val workspaceOrigin = "https://mail.example.com"

    @Test
    fun allowsSameOriginAndAboutBlank() {
        assertEquals(
            NavDecision.ALLOW_INTERNAL,
            NavigationGuard.classifyNavigation("https://mail.example.com/inbox?page=2", workspaceOrigin),
        )
        assertEquals(
            NavDecision.ALLOW_INTERNAL,
            NavigationGuard.classifyNavigation("https://mail.example.com:443/settings", workspaceOrigin),
        )
        assertEquals(
            NavDecision.ALLOW_INTERNAL,
            NavigationGuard.classifyNavigation("about:blank", workspaceOrigin),
        )
        assertEquals(
            NavDecision.ALLOW_INTERNAL,
            NavigationGuard.classifyNavigation("http://127.0.0.1:18470/api/v1/health", "http://127.0.0.1:18470"),
        )
    }

    @Test
    fun opensExternalForOtherOriginsAndMailtoOrTel() {
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("https://docs.example.org/help", workspaceOrigin),
        )
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("http://mail.example.com/downgrade", workspaceOrigin),
        )
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("https://mail.example.com:8443/other", workspaceOrigin),
        )
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("mailto:alice@example.com", workspaceOrigin),
        )
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("tel:+15551234567", workspaceOrigin),
        )
    }

    @Test
    fun blocksDangerousSchemesAndProtocolRelativeUrls() {
        val blockedTargets = listOf(
            "javascript:alert(1)",
            "JAVASCRIPT:void(0)",
            "file:///etc/passwd",
            "content://com.android.contacts/data",
            "data:text/html,<script>alert(1)</script>",
            "blob:https://mail.example.com/uuid",
            "intent://scan/#Intent;scheme=zxing;end",
            "vbscript:msgbox(1)",
            "//evil.example/phish",
            "/\\evil.example/phish",
            "\\evil.example/phish",
            "https://mail.example.com\\@evil.example/",
            "ftp://files.example.com/a",
            "about:srcdoc",
            "mailto:",
            "tel:   ",
            "https://mail.example.com/bad\r\nheader",
            "",
        )

        for (target in blockedTargets) {
            assertEquals(
                "Expected BLOCK for '$target'",
                NavDecision.BLOCK,
                NavigationGuard.classifyNavigation(target, workspaceOrigin),
            )
        }
    }

    @Test
    fun handlesUserinfoConfusionUsingLastAtHost() {
        assertEquals(
            NavDecision.OPEN_EXTERNAL,
            NavigationGuard.classifyNavigation("https://mail.example.com@evil.example/login", workspaceOrigin),
        )
    }

    @Test
    fun resolveSameOriginPathAcceptsValidRelativePaths() {
        assertEquals(
            "https://mail.example.com/",
            NavigationGuard.resolveSameOriginPath(workspaceOrigin, null),
        )
        assertEquals(
            "https://mail.example.com/api/v1/auth/oidc/start",
            NavigationGuard.resolveSameOriginPath(workspaceOrigin, "/api/v1/auth/oidc/start"),
        )
        assertEquals(
            "https://mail.example.com/inbox?folder=sent#top",
            NavigationGuard.resolveSameOriginPath(workspaceOrigin, "/inbox?folder=sent#top"),
        )
        assertEquals(
            "http://[::1]:18470/api/v1/health",
            NavigationGuard.resolveSameOriginPath("http://[::1]:18470", "/api/v1/health"),
        )
    }

    @Test
    fun resolveSameOriginPathRejectsProtocolRelativeAndEscapes() {
        val invalidPaths = listOf(
            "//evil.example/steal",
            "/\\evil.example/steal",
            "/\\/evil.example/steal",
            "https://evil.example/absolute",
            "javascript:alert(1)",
            "inbox/no-leading-slash",
            "/path\\with\\backslash",
            "/path\nwithnewline",
        )
        for (path in invalidPaths) {
            var threw = false
            try {
                NavigationGuard.resolveSameOriginPath(workspaceOrigin, path)
            } catch (_: IllegalArgumentException) {
                threw = true
            }
            assertTrue("Expected IllegalArgumentException for '$path'", threw)
        }
    }

    @Test
    fun validatesExternalAndHttpUrls() {
        assertTrue(NavigationGuard.isAllowedExternalUrl("https://example.com/a"))
        assertTrue(NavigationGuard.isAllowedExternalUrl("http://127.0.0.1:8080/a"))
        assertTrue(NavigationGuard.isAllowedExternalUrl("mailto:bob@example.com"))
        assertTrue(NavigationGuard.isAllowedExternalUrl("tel:+15550001111"))
        assertFalse(NavigationGuard.isAllowedExternalUrl("file:///tmp/a"))
        assertFalse(NavigationGuard.isAllowedExternalUrl("javascript:alert(1)"))
        assertFalse(NavigationGuard.isAllowedExternalUrl("intent://foo"))
        assertFalse(NavigationGuard.isAllowedExternalUrl("//evil.example"))

        assertTrue(NavigationGuard.isAllowedHttpUrl("https://accounts.example.com/oauth"))
        assertTrue(NavigationGuard.isAllowedHttpUrl("http://localhost:8080/oauth"))
        assertFalse(NavigationGuard.isAllowedHttpUrl("mailto:bob@example.com"))
        assertFalse(NavigationGuard.isAllowedHttpUrl("tel:+15550001111"))
        assertFalse(NavigationGuard.isAllowedHttpUrl("javascript:alert(1)"))
    }

    @Test
    fun extractHostPortNormalizesDefaultAndIpv6Ports() {
        assertEquals("mail.example.com:443", NavigationGuard.extractHostPort("https://MAIL.example.com/inbox"))
        assertEquals("127.0.0.1:80", NavigationGuard.extractHostPort("http://127.0.0.1/"))
        assertEquals("[::1]:18470", NavigationGuard.extractHostPort("http://[::1]:18470/api"))
        assertNull(NavigationGuard.extractHostPort("ftp://example.com"))
    }
}
