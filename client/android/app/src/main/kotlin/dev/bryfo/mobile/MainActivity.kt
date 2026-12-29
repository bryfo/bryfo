package dev.bryfo.mobile

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import java.io.File
import dev.bryfo.mobile.background.MailSyncWorker
import dev.bryfo.mobile.background.NotificationHelper
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.engine.LocalEngineSnapshot
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.EventChannel
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import org.json.JSONObject

class MainActivity : FlutterActivity() {

    private val ioScope = CoroutineScope(Dispatchers.IO + SupervisorJob())

    private var eventSink: EventChannel.EventSink? = null
    private var statusJob: Job? = null
    private var pendingTargetUrl: String? = null
    private var pendingPermissionResult: MethodChannel.Result? = null

    private val engineEventListener: (String, String) -> Unit = { kind, payloadJson ->
        emitEvent(kind, payloadJson)
    }

    private val app: BryfoApp
        get() = application as BryfoApp

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        captureTargetUrl(intent, emitImmediately = false)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        captureTargetUrl(intent, emitImmediately = true)
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)

        val messenger = flutterEngine.dartExecutor.binaryMessenger

        MethodChannel(messenger, CHANNEL_LOCAL_ENGINE).setMethodCallHandler(::handleEngineCall)
        MethodChannel(messenger, CHANNEL_BACKGROUND).setMethodCallHandler(::handleBackgroundCall)
        MethodChannel(messenger, CHANNEL_UPDATER).setMethodCallHandler(::handleUpdaterCall)

        EventChannel(messenger, CHANNEL_ENGINE_EVENTS).setStreamHandler(
            object : EventChannel.StreamHandler {
                override fun onListen(arguments: Any?, events: EventChannel.EventSink?) {
                    eventSink = events
                    app.addEngineEventListener(engineEventListener)
                    statusJob?.cancel()
                    statusJob = ioScope.launch {
                        app.localEngineHost.status.collect { snapshot ->
                            emitStatus(snapshot)
                        }
                    }
                }

                override fun onCancel(arguments: Any?) {
                    statusJob?.cancel()
                    statusJob = null
                    app.removeEngineEventListener(engineEventListener)
                    eventSink = null
                }
            },
        )
    }

    override fun onDestroy() {
        statusJob?.cancel()
        statusJob = null
        app.removeEngineEventListener(engineEventListener)
        eventSink = null
        pendingPermissionResult = null
        ioScope.cancel()
        super.onDestroy()
    }

    private fun handleEngineCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "start" -> {
                val port = call.argument<Int>("preferredPort") ?: LocalEngineHost.DEFAULT_PORT
                runEngineTask(result, "ENGINE_START_FAILED") {
                    app.localEngineHost.start(port).toMap()
                }
            }
            "restart" -> {
                val port = call.argument<Int>("preferredPort") ?: LocalEngineHost.DEFAULT_PORT
                runEngineTask(result, "ENGINE_RESTART_FAILED") {
                    app.localEngineHost.restart(port).toMap()
                }
            }
            "stop" -> runEngineTask(result, "ENGINE_STOP_FAILED") {
                app.localEngineHost.stop().toMap()
            }
            "pause" -> runEngineTask(result, "ENGINE_PAUSE_FAILED") {
                app.localEngineHost.pause().toMap()
            }
            "resume" -> runEngineTask(result, "ENGINE_RESUME_FAILED") {
                app.localEngineHost.resume().toMap()
            }
            "trimMemory" -> {
                ioScope.launch {
                    app.localEngineHost.trimMemory()
                    runOnUiThread { result.success(null) }
                }
            }
            "syncNow" -> runEngineTask(result, "ENGINE_SYNC_FAILED") {
                app.localEngineHost.syncNowForBackground()
            }
            "getStatus" -> {
                result.success(app.localEngineHost.getStatusSnapshot().toMap())
            }
            "bootstrapSessionCookie" -> runEngineTask(result, "BOOTSTRAP_FAILED") {
                val (baseUrl, setCookie) = app.localEngineHost.bootstrapSessionCookie()
                val cookieValue = setCookie.substringBefore(';').substringAfter('=', "")
                mapOf(
                    "baseUrl" to baseUrl,
                    "setCookie" to setCookie,
                    "cookieValue" to cookieValue,
                )
            }
            "getRecentLogs" -> {
                result.success(app.localEngineHost.getRecentLogs())
            }
            else -> result.notImplemented()
        }
    }

    private fun handleBackgroundCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "scheduleSync" -> {
                val intervalMinutes = call.argument<Int>("intervalMinutes") ?: 0
                val wifiOnly = call.argument<Boolean>("wifiOnly") ?: true
                try {
                    MailSyncWorker.schedule(applicationContext, intervalMinutes, wifiOnly)
                    result.success(null)
                } catch (e: Exception) {
                    result.error("SYNC_SCHEDULE_FAILED", e.message ?: e.javaClass.simpleName, null)
                }
            }
            "cancelSync" -> {
                try {
                    MailSyncWorker.cancel(applicationContext)
                    result.success(null)
                } catch (e: Exception) {
                    result.error("SYNC_CANCEL_FAILED", e.message ?: e.javaClass.simpleName, null)
                }
            }
            "requestNotificationPermission" -> {
                requestNotificationPermission(result)
            }
            "showNotification" -> {
                val title = call.argument<String>("title").orEmpty()
                val body = call.argument<String>("body").orEmpty()
                val url = call.argument<String>("url")
                val otpCode = call.argument<String>("otpCode")
                try {
                    app.notificationHelper.showNotification(title, body, url, otpCode)
                    result.success(null)
                } catch (e: Exception) {
                    result.error("NOTIFICATION_FAILED", e.message ?: e.javaClass.simpleName, null)
                }
            }
            "getInitialTargetUrl" -> {
                val url = pendingTargetUrl
                pendingTargetUrl = null
                result.success(url)
            }
            else -> result.notImplemented()
        }
    }

    private fun handleUpdaterCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "getSupportedAbis" -> {
                result.success(Build.SUPPORTED_ABIS.toList())
            }
            "canRequestPackageInstalls" -> {
                result.success(packageManager.canRequestPackageInstalls())
            }
            "openInstallUnknownAppsSettings" -> {
                try {
                    val intent = Intent(
                        Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:$packageName"),
                    ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    startActivity(intent)
                    result.success(true)
                } catch (e: Exception) {
                    result.error("OPEN_SETTINGS_FAILED", e.message ?: e.javaClass.simpleName, null)
                }
            }
            "installApk" -> {
                val rawPath = call.argument<String>("path")?.trim().orEmpty()
                if (rawPath.isEmpty()) {
                    result.error("INVALID_APK_PATH", "APK path is empty", null)
                    return
                }
                try {
                    val updatesRoot = File(cacheDir, "bryfo-updates").canonicalFile
                    val apkFile = File(rawPath).canonicalFile
                    val rootPrefix = updatesRoot.path + File.separator
                    if (!apkFile.path.startsWith(rootPrefix) || !apkFile.name.endsWith(".apk", ignoreCase = true)) {
                        result.error("INVALID_APK_PATH", "APK must reside inside app update cache", null)
                        return
                    }
                    if (!apkFile.isFile || apkFile.length() <= 0L) {
                        result.error("APK_NOT_FOUND", "Downloaded APK file does not exist", null)
                        return
                    }
                    if (!packageManager.canRequestPackageInstalls()) {
                        result.success("needs_permission")
                        return
                    }
                    val apkUri = FileProvider.getUriForFile(
                        this,
                        "$packageName.update_fileprovider",
                        apkFile,
                    )
                    val intent = Intent(Intent.ACTION_VIEW).apply {
                        setDataAndType(apkUri, "application/vnd.android.package-archive")
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    }
                    startActivity(intent)
                    result.success("launched")
                } catch (e: Exception) {
                    result.error("APK_INSTALL_FAILED", e.message ?: e.javaClass.simpleName, null)
                }
            }
            else -> result.notImplemented()
        }
    }

    private fun requestNotificationPermission(result: MethodChannel.Result) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            result.success(true)
            return
        }
        val granted = ContextCompat.checkSelfPermission(
            this,
            Manifest.permission.POST_NOTIFICATIONS,
        ) == PackageManager.PERMISSION_GRANTED
        if (granted) {
            result.success(true)
            return
        }
        if (pendingPermissionResult != null) {
            result.error("PERMISSION_IN_PROGRESS", "Notification permission request already active", null)
            return
        }
        pendingPermissionResult = result
        ActivityCompat.requestPermissions(
            this,
            arrayOf(Manifest.permission.POST_NOTIFICATIONS),
            REQ_POST_NOTIFICATIONS,
        )
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_POST_NOTIFICATIONS) {
            val granted = grantResults.isNotEmpty() &&
                grantResults[0] == PackageManager.PERMISSION_GRANTED
            pendingPermissionResult?.success(granted)
            pendingPermissionResult = null
        }
    }

    private fun runEngineTask(
        result: MethodChannel.Result,
        errorCode: String,
        block: () -> Any?,
    ) {
        ioScope.launch {
            try {
                val value = block()
                runOnUiThread { result.success(value) }
            } catch (e: Exception) {
                runOnUiThread {
                    result.error(errorCode, e.message ?: e.javaClass.simpleName, null)
                }
            }
        }
    }

    private fun captureTargetUrl(intent: Intent?, emitImmediately: Boolean) {
        if (intent == null) return
        val extraUrl = intent.getStringExtra(NotificationHelper.EXTRA_TARGET_URL)
            ?.takeIf { it.isNotBlank() }
        val deepLinkUrl = intent.dataString?.takeIf { it.startsWith("bryfo://") }
        val resolved = extraUrl ?: deepLinkUrl ?: return

        pendingTargetUrl = resolved
        if (emitImmediately) {
            val payload = JSONObject().put("url", resolved).toString()
            emitEvent("app.target_url", payload)
        }
    }

    private fun emitStatus(snapshot: LocalEngineSnapshot) {
        val payload = JSONObject()
            .put("state", snapshot.state)
            .put("port", snapshot.port)
            .put("url", snapshot.url ?: JSONObject.NULL)
            .put("error", snapshot.error ?: JSONObject.NULL)
            .put("paused", snapshot.paused)
            .put("running", snapshot.running)
            .toString()
        emitEvent("engine.status", payload)
    }

    private fun emitEvent(kind: String, payloadJson: String) {
        val sink = eventSink ?: return
        runOnUiThread {
            if (eventSink === sink) {
                sink.success(
                    mapOf(
                        "kind" to kind,
                        "payload" to payloadJson,
                    ),
                )
            }
        }
    }

    companion object {
        private const val CHANNEL_LOCAL_ENGINE = "dev.bryfo.mobile/local_engine"
        private const val CHANNEL_ENGINE_EVENTS = "dev.bryfo.mobile/engine_events"
        private const val CHANNEL_BACKGROUND = "dev.bryfo.mobile/background"
        private const val CHANNEL_UPDATER = "dev.bryfo.mobile/updater"
        private const val REQ_POST_NOTIFICATIONS = 1001
    }
}
