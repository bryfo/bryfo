package dev.bryfo.mobile.workspace

import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerDiscoveryTest {

    @Test
    fun normalizeServerUrlAcceptsValidHttpAndHttps() {
        assertEquals("https://mail.example.com", ServerDiscovery.normalizeServerUrl("https://MAIL.EXAMPLE.COM/"))
        assertEquals("https://mail.example.com", ServerDiscovery.normalizeServerUrl("  https://mail.example.com:443///  "))
        assertEquals("http://127.0.0.1:18470", ServerDiscovery.normalizeServerUrl("http://127.0.0.1:18470/"))
        assertEquals("http://localhost", ServerDiscovery.normalizeServerUrl("http://localhost:80/"))
        assertEquals("https://mail.example.com:8443/bryfo", ServerDiscovery.normalizeServerUrl("https://mail.example.com:8443/bryfo/"))
        assertEquals("http://[::1]:8080", ServerDiscovery.normalizeServerUrl("http://[::1]:8080/"))
    }

    @Test
    fun normalizeServerUrlRejectsUnsafeOrMalformedUrls() {
        assertNull(ServerDiscovery.normalizeServerUrl(""))
        assertNull(ServerDiscovery.normalizeServerUrl("   "))
        assertNull(ServerDiscovery.normalizeServerUrl("//evil.example"))
        assertNull(ServerDiscovery.normalizeServerUrl("file:///etc/passwd"))
        assertNull(ServerDiscovery.normalizeServerUrl("javascript:alert(1)"))
        assertNull(ServerDiscovery.normalizeServerUrl("ftp://mail.example.com"))
        assertNull(ServerDiscovery.normalizeServerUrl("mail.example.com"))
        assertNull(ServerDiscovery.normalizeServerUrl("https://user:pass@mail.example.com"))
        assertNull(ServerDiscovery.normalizeServerUrl("https://mail.example.com?x=1"))
        assertNull(ServerDiscovery.normalizeServerUrl("https://mail.example.com#frag"))
    }

    @Test
    fun originKeyAndHostPortAreCanonical() {
        assertEquals("https://mail.example.com:443", ServerDiscovery.originKey("https://MAIL.EXAMPLE.COM/sub"))
        assertEquals("https://mail.example.com:443", ServerDiscovery.originKey("https://mail.example.com:443"))
        assertEquals("127.0.0.1:18470", ServerDiscovery.hostPortOf("http://127.0.0.1:18470/"))
        assertEquals("mail.example.com:443", ServerDiscovery.hostPortOf("https://mail.example.com"))
    }

    @Test
    fun discoverParsesBryfoProvidersEndpoint() = runTest {
        val server = MockWebServer()
        try {
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "application/json")
                    .setBody("""{"site_name":"Bryfo Test","deployment_mode":"self_hosted","server_version":"1.2.3"}"""),
            )
            server.start()
            val port = server.port

            val res = ServerDiscovery.discover("http://127.0.0.1:$port/")
            assertTrue(res.ok)
            assertEquals("http://127.0.0.1:$port", res.normalizedUrl)
            assertEquals("Bryfo Test", res.siteName)
            assertEquals("self_hosted", res.deploymentMode)
            assertEquals("1.2.3", res.serverVersion)
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun discoverRejectsNonBryfoPayloadAndBadUrls() = runTest {
        val badUrl = ServerDiscovery.discover("javascript:alert(1)")
        assertFalse(badUrl.ok)

        val server = MockWebServer()
        try {
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "application/json")
                    .setBody("""{"hello":"world"}"""),
            )
            server.start()
            val port = server.port

            val res = ServerDiscovery.discover("http://127.0.0.1:$port")
            assertFalse(res.ok)
        } finally {
            server.shutdown()
        }
    }
}
