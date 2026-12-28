package dev.bryfo.mobile.workspace

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class WorkspaceStoreTest {

    @Test
    fun upsertCloudAndLocalWorkspaces() = runTest {
        val store = WorkspaceStore.createInMemory()
        assertNull(store.getActiveWorkspace())

        val cloud = store.upsertCloudWorkspace()
        assertEquals(WorkspaceStore.CLOUD_WORKSPACE_ID, cloud.id)
        assertEquals(WorkspaceKind.CLOUD, cloud.kind)
        assertEquals("https://app.bryfo.com", cloud.url)
        assertEquals(cloud.id, store.activeWorkspaceId.value)

        val local = store.upsertLocalWorkspace("http://127.0.0.1:18470/")
        assertEquals(WorkspaceStore.LOCAL_WORKSPACE_ID, local.id)
        assertEquals(WorkspaceKind.LOCAL, local.kind)
        assertEquals("http://127.0.0.1:18470", local.url)
        assertEquals(2, store.workspaces.value.size)
        // Active stays on first-created cloud until switched.
        assertEquals(cloud.id, store.activeWorkspaceId.value)
    }

    @Test
    fun addSelfHostedDeduplicatesOrigin() = runTest {
        val store = WorkspaceStore.createInMemory()

        val first = store.addSelfHostedWorkspace(
            name = "Acme Mail",
            url = "https://MAIL.EXAMPLE.COM:443/",
            deploymentMode = "self_hosted",
            serverVersion = "1.0.0",
        )
        val duplicate = store.addSelfHostedWorkspace(
            name = "Acme Mail Updated",
            url = "https://mail.example.com",
            deploymentMode = "self_hosted",
            serverVersion = "1.1.0",
        )

        assertEquals(1, store.workspaces.value.size)
        assertEquals(first.id, duplicate.id)
        assertEquals("Acme Mail Updated", duplicate.name)
        assertEquals("1.1.0", duplicate.serverVersion)
    }

    @Test
    fun removeWorkspaceRefusesLastAndUpdatesActive() = runTest {
        val store = WorkspaceStore.createInMemory()
        val cloud = store.upsertCloudWorkspace()

        assertFalse(store.removeWorkspace(cloud.id))
        assertEquals(1, store.workspaces.value.size)

        val self = store.addSelfHostedWorkspace("Example", "https://mail.example.com")
        store.selectWorkspace(self.id)
        assertEquals(self.id, store.activeWorkspaceId.value)

        assertTrue(store.removeWorkspace(self.id))
        assertEquals(1, store.workspaces.value.size)
        assertEquals(cloud.id, store.activeWorkspaceId.value)
        assertFalse(store.removeWorkspace("does-not-exist"))
    }

    @Test
    fun settingsAndCertPinsPersistAcrossReload() = runTest {
        var persisted: String? = null
        val store1 = WorkspaceStore.createInMemory(nowMs = { 1700000000000L })
        val fp = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"

        store1.upsertCloudWorkspace()
        store1.setOnboardingCompleted(true)
        store1.updateSettings {
            it.copy(
                defaultCloudUrl = "https://cloud.example.com/",
                syncIntervalMinutes = 30,
                wifiOnlySync = true,
            )
        }
        store1.trustCert("Mail.Example.Com:8443", fp.lowercase())
        assertTrue(store1.isCertTrusted("mail.example.com:8443", fp))
        assertFalse(store1.isCertTrusted("mail.example.com:443", fp))

        store1.removeTrustedCert("mail.example.com:8443")
        assertFalse(store1.isCertTrusted("mail.example.com:8443", fp))

        // Verify load() handles pre-populated JSON cleanly.
        persisted = """
            {
              "version": 1,
              "onboarding_completed": true,
              "active_workspace_id": "self-1",
              "workspaces": [
                {"id": "self-1", "name": "Office", "url": "https://mail.example.com/", "kind": "SELF_HOSTED", "deployment_mode": "self_hosted", "server_version": "2.0.0"}
              ],
              "settings": {
                "default_cloud_url": "https://app.bryfo.com",
                "sync_interval_minutes": 45,
                "wifi_only_sync": true
              },
              "trusted_certs": [
                {"host_port": "mail.example.com:8443", "fingerprint_sha256": "$fp", "added_at_epoch_ms": 1700000000000}
              ]
            }
        """.trimIndent()
        val reloaded = WorkspaceStore.createInMemory(initialJson = persisted)
        reloaded.load()

        assertTrue(reloaded.onboardingCompleted.value)
        assertNotNull(reloaded.getActiveWorkspace())
        assertEquals("https://mail.example.com", reloaded.getActiveWorkspace()?.url)
        assertEquals(45, reloaded.settings.value.syncIntervalMinutes)
        assertTrue(reloaded.settings.value.wifiOnlySync)
        assertTrue(reloaded.isCertTrusted("mail.example.com:8443", fp))
    }

    @Test
    fun setOnboardingCompletedPersistsBeforeEmittingFlow() = runTest {
        var sawPersistedBeforeFlowFlip = false
        var savedJson: String? = null
        lateinit var store: WorkspaceStore
        store = WorkspaceStore.createInMemory(
            onSave = { raw ->
                savedJson = raw
                if (raw.contains("\"onboarding_completed\":true") && !store.onboardingCompleted.value) {
                    sawPersistedBeforeFlowFlip = true
                }
            },
        )

        store.upsertLocalWorkspace("http://127.0.0.1:18470")
        store.setOnboardingCompleted(true)

        assertTrue(sawPersistedBeforeFlowFlip)
        assertTrue(store.onboardingCompleted.value)
        assertTrue(savedJson.orEmpty().contains("\"onboarding_completed\":true"))
    }
}
