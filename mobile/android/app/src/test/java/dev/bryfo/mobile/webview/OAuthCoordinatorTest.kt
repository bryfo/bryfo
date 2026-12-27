package dev.bryfo.mobile.webview

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.URI

class OAuthCoordinatorTest {
    @Test
    fun pkceMatchesRfc7636S256TestVector() {
        // RFC 7636 Appendix B official test vector.
        val verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
        val expectedChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
        assertEquals(expectedChallenge, OAuthCoordinator.computeCodeChallengeS256(verifier))
    }

    @Test
    fun generateCodeVerifierProducesValidUrlSafeToken() {
        val verifier = OAuthCoordinator.generateCodeVerifier()
        assertTrue("Expected length 43..128, got ${verifier.length}", verifier.length in 43..128)
        assertTrue(Regex("^[A-Za-z0-9\\-._~]+$").matches(verifier))
        val challenge = OAuthCoordinator.computeCodeChallengeS256(verifier)
        assertEquals(43, challenge.length)
        assertTrue(!challenge.contains('=') && !challenge.contains('+') && !challenge.contains('/'))
    }

    @Test
    fun buildOidcStartUrlAppendsPkceAndRejectsUnsafeStartPath() {
        val url = OAuthCoordinator.buildOidcStartUrl(
            workspaceOrigin = "https://mail.example.com",
            startPath = "/api/v1/auth/oidc/start?provider=sso",
            codeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
        )
        val uri = URI(url)
        assertEquals("https", uri.scheme)
        assertEquals("mail.example.com", uri.host)
        assertEquals("/api/v1/auth/oidc/start", uri.path)
        assertTrue(uri.rawQuery.contains("provider=sso"))
        assertTrue(uri.rawQuery.contains("client=desktop"))
        assertTrue(uri.rawQuery.contains("code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"))
        assertTrue(uri.rawQuery.contains("code_challenge_method=S256"))

        var threw = false
        try {
            OAuthCoordinator.buildOidcStartUrl(
                workspaceOrigin = "https://mail.example.com",
                startPath = "//evil.example/oidc",
                codeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
            )
        } catch (_: IllegalArgumentException) {
            threw = true
        }
        assertTrue(threw)
    }

    @Test
    fun parseDeepLinkParsesOidcAndMailCallbacks() {
        val oidc = OAuthCoordinator.parseDeepLink("bryfo://oidc-callback?ticket=tkt_123&state=st_456")
        assertNotNull(oidc)
        assertEquals("oidc", oidc?.kind)
        assertEquals("tkt_123", oidc?.ticket)
        assertEquals("st_456", oidc?.state)
        assertNull(oidc?.error)

        val mailOk = OAuthCoordinator.parseDeepLink("bryfo://oauth-done?provider=google&status=ok")
        assertNotNull(mailOk)
        assertEquals("mail", mailOk?.kind)
        assertEquals("google", mailOk?.provider)
        assertEquals("ok", mailOk?.status)
        assertNull(mailOk?.error)

        val mailErr = OAuthCoordinator.parseDeepLink("bryfo://oauth-done?provider=microsoft&status=ok&error=access_denied")
        assertNotNull(mailErr)
        assertEquals("mail", mailErr?.kind)
        assertEquals("microsoft", mailErr?.provider)
        assertEquals("error", mailErr?.status)
        assertEquals("access_denied", mailErr?.error)

        assertNull(OAuthCoordinator.parseDeepLink("https://mail.example.com/oidc-callback?ticket=tkt"))
        assertNull(OAuthCoordinator.parseDeepLink("bryfo://oidc-callback"))
        assertNull(OAuthCoordinator.parseDeepLink("bryfo://unknown-route?foo=bar"))
    }

    @Test
    fun oidcFlowStoresVerifierIsSingleUseAndExpires() {
        val coordinator = newCoordinator()
        val startUrl = coordinator.prepareOAuthUrl(
            workspaceId = "ws-cloud",
            workspaceOrigin = "https://mail.example.com",
            kind = "oidc",
            provider = null,
            authUrl = null,
            startPath = "/api/v1/auth/oidc/start",
            nowMs = 1_000L,
        )
        val challenge = Regex("code_challenge=([^&]+)").find(startUrl)?.groupValues?.get(1)
        assertNotNull(challenge)

        val result = coordinator.resolveDeepLink(
            "bryfo://oidc-callback?ticket=tk_abc&state=s1",
            nowMs = 2_000L,
        )
        assertNotNull(result)
        assertEquals("ws-cloud", result?.workspaceId)
        val json = result!!.payloadJson
        assertTrue(json.contains("\"kind\":\"oidc\""))
        assertTrue(json.contains("\"ticket\":\"tk_abc\""))
        assertTrue(json.contains("\"state\":\"s1\""))
        val verifier = Regex("\"codeVerifier\":\"([^\"]+)\"").find(json)?.groupValues?.get(1)
        assertNotNull(verifier)
        assertEquals(challenge, OAuthCoordinator.computeCodeChallengeS256(verifier!!))

        // Replay must fail (single-use flow).
        assertNull(coordinator.resolveDeepLink("bryfo://oidc-callback?ticket=tk_abc", nowMs = 2_500L))

        // Expired flow must fail.
        coordinator.prepareOAuthUrl(
            workspaceId = "ws-cloud",
            workspaceOrigin = "https://mail.example.com",
            kind = "oidc",
            provider = null,
            authUrl = null,
            startPath = "/api/v1/auth/oidc/start",
            nowMs = 10_000L,
        )
        assertNull(
            coordinator.resolveDeepLink(
                "bryfo://oidc-callback?ticket=tk_late",
                nowMs = 10_000L + OAuthCoordinator.PENDING_OAUTH_TTL_MS + 1L,
            ),
        )
    }

    @Test
    fun mailFlowRejectsNonHttpSchemesAndMatchesProvider() {
        val coordinator = newCoordinator()

        var threw = false
        try {
            coordinator.prepareOAuthUrl(
                workspaceId = "ws-1",
                workspaceOrigin = "https://mail.example.com",
                kind = "mail",
                provider = "google",
                authUrl = "javascript:alert(1)",
                startPath = null,
                nowMs = 1_000L,
            )
        } catch (_: IllegalArgumentException) {
            threw = true
        }
        assertTrue(threw)

        coordinator.prepareOAuthUrl(
            workspaceId = "ws-1",
            workspaceOrigin = "https://mail.example.com",
            kind = "mail",
            provider = "google",
            authUrl = "https://accounts.example.com/o/oauth2/auth",
            startPath = null,
            nowMs = 1_000L,
        )
        coordinator.prepareOAuthUrl(
            workspaceId = "ws-2",
            workspaceOrigin = "https://self.example.com",
            kind = "mail",
            provider = "microsoft",
            authUrl = "https://login.example.com/oauth2/v2.0/authorize",
            startPath = null,
            nowMs = 1_500L,
        )

        val googleResult = coordinator.resolveDeepLink(
            "bryfo://oauth-done?provider=google&status=ok",
            nowMs = 2_000L,
        )
        assertNotNull(googleResult)
        assertEquals("ws-1", googleResult?.workspaceId)
        assertTrue(googleResult!!.payloadJson.contains("\"status\":\"ok\""))
        assertTrue(googleResult.payloadJson.contains("\"provider\":\"google\""))
    }

    private fun newCoordinator(): OAuthFlowStore = OAuthFlowStore()
}
