package dev.bryfo.mobile.workspace

enum class WorkspaceKind {
    CLOUD,
    SELF_HOSTED,
    LOCAL,
}

data class WorkspaceConfig(
    val id: String,
    val name: String,
    val url: String,
    val kind: WorkspaceKind,
    val deploymentMode: String? = null,
    val serverVersion: String? = null,
)

data class AndroidSettings(
    val defaultCloudUrl: String = "https://app.bryfo.com",
    val syncIntervalMinutes: Int = 15,
    val wifiOnlySync: Boolean = false,
)

data class AppearanceState(
    val skin: String = "contrast",
    val resolvedTheme: String = "light",
    val lang: String = "zh-CN",
)

data class CertPromptRequest(
    val requestId: String,
    val hostPort: String,
    val fingerprintSha256: String,
    val subject: String,
    val issuer: String,
    val onDecision: (Boolean) -> Unit,
)

data class LocalEngineSnapshot(
    val state: String = "stopped",
    val port: Int = 0,
    val url: String? = null,
    val error: String? = null,
    val paused: Boolean = false,
)

data class DiscoveryResult(
    val ok: Boolean,
    val normalizedUrl: String,
    val siteName: String? = null,
    val deploymentMode: String? = null,
    val serverVersion: String? = null,
    val error: String? = null,
)

data class TrustedCertPin(
    val hostPort: String,
    val fingerprintSha256: String,
    val addedAtEpochMs: Long,
)
