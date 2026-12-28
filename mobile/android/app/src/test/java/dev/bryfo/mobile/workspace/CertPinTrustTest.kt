package dev.bryfo.mobile.workspace

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.math.BigInteger
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.ProxySelector
import java.net.SocketAddress
import java.net.URI
import java.security.Principal
import java.security.PublicKey
import java.security.cert.X509Certificate
import java.util.Date

class CertPinTrustTest {

    @Test
    fun computesUppercaseColonSeparatedSha256Fingerprint() = runTest {
        val store = WorkspaceStore.createInMemory()
        val trust = CertPinTrust(store)
        val cert = fakeCert(byteArrayOf(1, 2, 3, 4))

        val fp = trust.computeSha256Fingerprint(cert)
        val parts = fp.split(":")
        assertEquals(32, parts.size)
        assertTrue(parts.all { it.length == 2 && it.all { ch -> ch in '0'..'9' || ch in 'A'..'F' } })
        assertEquals(
            "9F:64:A7:47:E1:B9:7F:13:1F:AB:B6:B4:47:29:6C:9B:6F:02:01:E7:9F:B3:C5:35:6E:6C:77:E8:9B:6A:80:6A",
            fp,
        )
    }

    @Test
    fun trustMatchesOnlyExactHostPortAndFingerprint() = runTest {
        val store = WorkspaceStore.createInMemory()
        val trust = CertPinTrust(store)
        val certA = fakeCert(byteArrayOf(1, 2, 3, 4))
        val certB = fakeCert(byteArrayOf(5, 6, 7, 8))

        val fpA = trust.computeSha256Fingerprint(certA)
        store.trustCert("mail.example.com:8443", fpA)

        assertTrue(trust.isTrusted("MAIL.EXAMPLE.COM:8443", certA))
        assertFalse(trust.isTrusted("mail.example.com:443", certA))
        assertFalse(trust.isTrusted("other.example.com:8443", certA))
        assertFalse(trust.isTrusted("mail.example.com:8443", certB))
    }

    @Test
    fun buildOkHttpClientDisablesSslDowngradeRedirects() {
        val store = WorkspaceStore.createInMemory()
        val trust = CertPinTrust(store)

        val defaultClient = trust.buildOkHttpClient()
        assertFalse(defaultClient.followSslRedirects)

        val pinnedClient = trust.buildOkHttpClient(
            allowPinnedForHostPort = "mail.example.com:8443",
            connectTimeoutSec = 5,
            readTimeoutSec = 10,
        )
        assertFalse(pinnedClient.followSslRedirects)
        assertEquals(5000, pinnedClient.connectTimeoutMillis)
        assertEquals(10000, pinnedClient.readTimeoutMillis)
    }

    @Test
    fun formatHostPortHandlesIpv6() {
        assertEquals("mail.example.com:443", CertPinTrust.formatHostPort("MAIL.EXAMPLE.COM", 443))
        assertEquals("[::1]:8443", CertPinTrust.formatHostPort("::1", 8443))
        assertEquals("[::1]:8443", CertPinTrust.formatHostPort("[::1]", 8443))
    }

    @Test
    fun buildOkHttpClientBypassesProxyForLoopbackOnly() {
        val store = WorkspaceStore.createInMemory()
        val trust = CertPinTrust(store)
        val fakeProxy = Proxy(Proxy.Type.HTTP, InetSocketAddress.createUnresolved("proxy.example.com", 8080))
        val previousSelector = ProxySelector.getDefault()
        ProxySelector.setDefault(object : ProxySelector() {
            override fun select(uri: URI?): MutableList<Proxy> = mutableListOf(fakeProxy)
            override fun connectFailed(uri: URI?, sa: SocketAddress?, ioe: IOException?) {}
        })
        try {
            val client = trust.buildOkHttpClient()
            val selector = client.proxySelector
            assertEquals(
                listOf(Proxy.NO_PROXY),
                selector.select(URI("http://127.0.0.1:18470/api/v1/auth/local/bootstrap")),
            )
            assertEquals(
                listOf(Proxy.NO_PROXY),
                selector.select(URI("http://localhost:18470/healthz")),
            )
            assertEquals(
                listOf(Proxy.NO_PROXY),
                selector.select(URI("http://[::1]:18470/healthz")),
            )
            assertEquals(
                listOf(fakeProxy),
                selector.select(URI("https://app.bryfo.com/api/v1/auth/providers")),
            )
        } finally {
            ProxySelector.setDefault(previousSelector)
        }
    }

    private fun fakeCert(derBytes: ByteArray): X509Certificate {
        return object : X509Certificate() {
            override fun getEncoded(): ByteArray = derBytes
            override fun verify(key: PublicKey?) {}
            override fun verify(key: PublicKey?, sigProvider: String?) {}
            override fun toString(): String = "FakeCert"
            override fun getPublicKey(): PublicKey = throw UnsupportedOperationException()
            override fun hasUnsupportedCriticalExtension(): Boolean = false
            override fun getCriticalExtensionOIDs(): MutableSet<String> = mutableSetOf()
            override fun getNonCriticalExtensionOIDs(): MutableSet<String> = mutableSetOf()
            override fun getExtensionValue(oid: String?): ByteArray? = null
            override fun checkValidity() {}
            override fun checkValidity(date: Date?) {}
            override fun getVersion(): Int = 3
            override fun getSerialNumber(): BigInteger = BigInteger.ONE
            override fun getIssuerDN(): Principal = Principal { "CN=Fake" }
            override fun getSubjectDN(): Principal = Principal { "CN=Fake" }
            override fun getNotBefore(): Date = Date(0)
            override fun getNotAfter(): Date = Date(Long.MAX_VALUE)
            override fun getTBSCertificate(): ByteArray = derBytes
            override fun getSignature(): ByteArray = ByteArray(0)
            override fun getSigAlgName(): String = "SHA256withRSA"
            override fun getSigAlgOID(): String = "1.2.840.113549.1.1.11"
            override fun getSigAlgParams(): ByteArray? = null
            override fun getIssuerUniqueID(): BooleanArray? = null
            override fun getSubjectUniqueID(): BooleanArray? = null
            override fun getKeyUsage(): BooleanArray? = null
            override fun getBasicConstraints(): Int = -1
        }
    }
}
