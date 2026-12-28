package dev.bryfo.mobile.workspace

import okhttp3.OkHttpClient
import java.io.IOException
import java.net.Proxy
import java.net.ProxySelector
import java.net.SocketAddress
import java.net.URI
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Locale
import java.util.concurrent.TimeUnit
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/**
 * Manages TOFU (trust-on-first-use) SHA-256 certificate pinning for self-hosted Bryfo servers
 * using self-signed or private-CA TLS certificates.
 *
 * System CA trust is always checked first. A pinned fingerprint is accepted ONLY for the
 * exact matching `host:port` that the user explicitly trusted.
 */
class CertPinTrust(private val store: WorkspaceStore) {

    fun computeSha256Fingerprint(cert: X509Certificate): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(cert.encoded)
        return digest.joinToString(":") { byte -> "%02X".format(Locale.US, byte.toInt() and 0xFF) }
    }

    fun isTrusted(hostPort: String, cert: X509Certificate): Boolean {
        return store.isCertTrusted(hostPort, computeSha256Fingerprint(cert))
    }

    fun buildOkHttpClient(
        allowPinnedForHostPort: String? = null,
        connectTimeoutSec: Long = 15,
        readTimeoutSec: Long = 60,
    ): OkHttpClient {
        val builder = OkHttpClient.Builder()
            .proxySelector(LoopbackBypassProxySelector)
            .connectTimeout(connectTimeoutSec, TimeUnit.SECONDS)
            .readTimeout(readTimeoutSec, TimeUnit.SECONDS)
            .followSslRedirects(false)

        val normalizedPinHost = allowPinnedForHostPort
            ?.trim()
            ?.lowercase(Locale.US)
            ?.takeIf { it.isNotEmpty() }

        if (normalizedPinHost != null) {
            val defaultTm = loadSystemTrustManager()
            val pinningTm = object : X509TrustManager {
                override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                    defaultTm.checkClientTrusted(chain, authType)
                }

                override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                    try {
                        defaultTm.checkServerTrusted(chain, authType)
                    } catch (original: CertificateException) {
                        val leaf = chain?.firstOrNull()
                        if (leaf != null && isTrusted(normalizedPinHost, leaf)) {
                            return
                        }
                        throw original
                    }
                }

                override fun getAcceptedIssuers(): Array<X509Certificate> = defaultTm.acceptedIssuers
            }

            val sslContext = SSLContext.getInstance("TLS").apply {
                init(null, arrayOf(pinningTm), null)
            }
            val defaultHostnameVerifier = HttpsURLConnection.getDefaultHostnameVerifier()
            val pinningHostnameVerifier = HostnameVerifier { hostname, session ->
                if (defaultHostnameVerifier.verify(hostname, session)) {
                    return@HostnameVerifier true
                }
                val sessionHostPort = formatHostPort(hostname, session.peerPort)
                if (sessionHostPort != normalizedPinHost) {
                    return@HostnameVerifier false
                }
                val leaf = runCatching {
                    session.peerCertificates.firstOrNull() as? X509Certificate
                }.getOrNull() ?: return@HostnameVerifier false
                isTrusted(normalizedPinHost, leaf)
            }

            builder.sslSocketFactory(sslContext.socketFactory, pinningTm)
            builder.hostnameVerifier(pinningHostnameVerifier)
        }

        return builder.build()
    }

    private fun loadSystemTrustManager(): X509TrustManager {
        val tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm())
        tmf.init(null as KeyStore?)
        return tmf.trustManagers.filterIsInstance<X509TrustManager>().firstOrNull()
            ?: throw IllegalStateException("No default X509TrustManager available")
    }

    companion object {
        /**
         * Ensures requests targeting loopback (`127.0.0.1`, `localhost`, `::1`) never route
         * through a device/VPN HTTP proxy, preventing both local bootstrap failures and
         * accidental leakage of loopback session cookies or boot tokens.
         */
        private val LoopbackBypassProxySelector = object : ProxySelector() {
            override fun select(uri: URI?): MutableList<Proxy> {
                val host = uri?.host
                    ?.trim()
                    ?.lowercase(Locale.US)
                    ?.removePrefix("[")
                    ?.removeSuffix("]")
                    .orEmpty()
                if (host == "localhost" || host == "::1" || host == "127.0.0.1" || host.startsWith("127.")) {
                    return mutableListOf(Proxy.NO_PROXY)
                }
                return runCatching { ProxySelector.getDefault()?.select(uri) }
                    .getOrNull()
                    ?.takeIf { it.isNotEmpty() }
                    ?: mutableListOf(Proxy.NO_PROXY)
            }

            override fun connectFailed(uri: URI?, sa: SocketAddress?, ioe: IOException?) {
                runCatching { ProxySelector.getDefault()?.connectFailed(uri, sa, ioe) }
            }
        }

        internal fun formatHostPort(host: String, port: Int): String {
            val clean = host.trim().lowercase(Locale.US).removePrefix("[").removeSuffix("]")
            val formatted = if (clean.contains(":")) "[$clean]" else clean
            return "$formatted:$port"
        }
    }
}
