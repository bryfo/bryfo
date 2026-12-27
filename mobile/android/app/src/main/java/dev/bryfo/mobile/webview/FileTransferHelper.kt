package dev.bryfo.mobile.webview

import android.app.Activity
import android.content.ContentValues
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.webkit.CookieManager
import android.webkit.MimeTypeMap
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.lifecycleScope
import dev.bryfo.mobile.workspace.CertPinTrust
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Request
import java.io.ByteArrayInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.util.Base64
import java.util.Locale

/**
 * Handles WebView file uploads (via ActivityResult API), cookie-authenticated downloads,
 * and base64 blob exports written safely to Downloads via MediaStore (API 29+) or app-scoped storage (API 26-28).
 */
class FileTransferHelper(
    private val activity: ComponentActivity,
    private val certPinTrust: CertPinTrust,
) {
    private var pendingFilePathCallback: ValueCallback<Array<Uri>>? = null

    // Must be registered unconditionally during construction (before RESUMED lifecycle state).
    private val fileChooserLauncher: ActivityResultLauncher<Intent> =
        activity.registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
            val callback = pendingFilePathCallback
            pendingFilePathCallback = null
            if (callback == null) return@registerForActivityResult

            val intentData = result.data
            if (result.resultCode != Activity.RESULT_OK || intentData == null) {
                callback.onReceiveValue(null)
                return@registerForActivityResult
            }

            val uris = extractSelectedUris(result.resultCode, intentData)
            callback.onReceiveValue(if (uris.isNullOrEmpty()) null else uris)
        }

    fun handleShowFileChooser(
        filePathCallback: ValueCallback<Array<Uri>>,
        params: WebChromeClient.FileChooserParams,
    ): Boolean {
        // Release any stale callback so the WebView file input never locks permanently.
        clearPendingChooser()
        pendingFilePathCallback = filePathCallback

        val intent = buildChooserIntent(params)
        return try {
            fileChooserLauncher.launch(intent)
            true
        } catch (_: Exception) {
            clearPendingChooser()
            showToast("Unable to open file picker")
            true
        }
    }

    fun downloadWithCookies(
        url: String,
        userAgent: String,
        contentDisposition: String?,
        mimeType: String?,
    ) {
        val trimmedUrl = url.trim()
        if (!NavigationGuard.isAllowedHttpUrl(trimmedUrl)) {
            showToast("Download URL blocked")
            return
        }

        val safeFilename = sanitizeFilename(URLUtil.guessFileName(trimmedUrl, contentDisposition, mimeType))
        val safeMimeType = resolveSafeMimeType(mimeType, safeFilename)
        val cookies = runCatching { CookieManager.getInstance().getCookie(trimmedUrl) }.getOrNull()
        val hostPort = NavigationGuard.extractHostPort(trimmedUrl)

        showToast("Downloading $safeFilename...")

        activity.lifecycleScope.launch(Dispatchers.IO) {
            try {
                val client = certPinTrust.buildOkHttpClient(allowPinnedForHostPort = hostPort)
                val reqBuilder = Request.Builder()
                    .url(trimmedUrl)
                    .get()
                if (userAgent.isNotBlank()) {
                    reqBuilder.header("User-Agent", userAgent)
                }
                if (!cookies.isNullOrBlank()) {
                    reqBuilder.header("Cookie", cookies)
                }

                client.newCall(reqBuilder.build()).execute().use { response ->
                    if (!response.isSuccessful) {
                        throw IOException("HTTP ${response.code}")
                    }
                    val body = response.body ?: throw IOException("Empty response body")
                    val declaredLength = body.contentLength()
                    if (declaredLength > MAX_DOWNLOAD_BYTES) {
                        throw IOException("File exceeds maximum allowed size")
                    }

                    val headerMime = response.header("Content-Type")
                        ?.substringBefore(';')
                        ?.trim()
                    val finalMime = resolveSafeMimeType(headerMime ?: safeMimeType, safeFilename)

                    body.byteStream().use { input ->
                        saveStreamToDownloads(
                            filename = safeFilename,
                            mimeType = finalMime,
                            input = input,
                            maxBytes = MAX_DOWNLOAD_BYTES,
                        )
                    }
                }
                withContext(Dispatchers.Main) {
                    showToast("Saved $safeFilename")
                }
            } catch (e: Exception) {
                withContext(Dispatchers.Main) {
                    showToast("Download failed: ${e.message ?: "error"}")
                }
            }
        }
    }

    fun saveBase64File(filename: String, mimeType: String, base64Data: String) {
        val safeFilename = sanitizeFilename(filename)
        val safeMimeType = resolveSafeMimeType(mimeType, safeFilename)
        val stripped = stripDataUrlPrefix(base64Data.trim())

        if (stripped.isEmpty()) {
            showToast("File data is empty")
            return
        }
        if (stripped.length > BryfoJsBridge.MAX_BASE64_PAYLOAD_CHARS) {
            showToast("File exceeds 50 MiB limit")
            return
        }

        activity.lifecycleScope.launch(Dispatchers.IO) {
            try {
                val decoded = Base64.getMimeDecoder().decode(stripped)
                if (decoded.size.toLong() > MAX_BASE64_DECODED_BYTES) {
                    throw IOException("File exceeds 50 MiB limit")
                }
                ByteArrayInputStream(decoded).use { input ->
                    saveStreamToDownloads(
                        filename = safeFilename,
                        mimeType = safeMimeType,
                        input = input,
                        maxBytes = MAX_BASE64_DECODED_BYTES,
                    )
                }
                withContext(Dispatchers.Main) {
                    showToast("Saved $safeFilename")
                }
            } catch (e: Exception) {
                withContext(Dispatchers.Main) {
                    showToast("Save failed: ${e.message ?: "invalid file data"}")
                }
            }
        }
    }

    fun clearPendingChooser() {
        val callback = pendingFilePathCallback
        pendingFilePathCallback = null
        callback?.onReceiveValue(null)
    }

    private fun buildChooserIntent(params: WebChromeClient.FileChooserParams): Intent {
        val allowMultiple = params.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE
        val normalizedMimes = normalizeAcceptTypes(params.acceptTypes)

        val baseIntent = Intent(Intent.ACTION_GET_CONTENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, allowMultiple)
            when {
                normalizedMimes.size == 1 -> {
                    type = normalizedMimes[0]
                }
                normalizedMimes.size > 1 -> {
                    type = "*/*"
                    putExtra(Intent.EXTRA_MIME_TYPES, normalizedMimes.toTypedArray())
                }
                else -> {
                    type = "*/*"
                }
            }
        }

        val title = params.title?.takeIf { it.isNotBlank() } ?: "Select file"
        return Intent.createChooser(baseIntent, title)
    }

    private fun extractSelectedUris(resultCode: Int, data: Intent): Array<Uri>? {
        val clip = data.clipData
        if (clip != null && clip.itemCount > 0) {
            val list = ArrayList<Uri>(clip.itemCount)
            for (i in 0 until clip.itemCount) {
                clip.getItemAt(i)?.uri?.let { list.add(it) }
            }
            if (list.isNotEmpty()) {
                return list.toTypedArray()
            }
        }

        data.data?.let { return arrayOf(it) }
        return WebChromeClient.FileChooserParams.parseResult(resultCode, data)
    }

    private fun normalizeAcceptTypes(acceptTypes: Array<String>?): List<String> {
        if (acceptTypes.isNullOrEmpty()) return emptyList()
        val mimeMap = MimeTypeMap.getSingleton()
        val resolved = LinkedHashSet<String>()
        for (raw in acceptTypes) {
            for (part in raw.split(',')) {
                val token = part.trim().lowercase(Locale.ROOT)
                if (token.isEmpty()) continue
                if (token == "*/*") return emptyList()
                when {
                    token.contains('/') -> resolved.add(token)
                    token.startsWith('.') -> {
                        val ext = token.substring(1)
                        val guessed = mimeMap.getMimeTypeFromExtension(ext)
                        if (!guessed.isNullOrBlank()) resolved.add(guessed)
                    }
                }
            }
        }
        return resolved.toList()
    }

    private fun saveStreamToDownloads(
        filename: String,
        mimeType: String,
        input: InputStream,
        maxBytes: Long,
    ) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val resolver = activity.contentResolver
            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, filename)
                put(MediaStore.Downloads.MIME_TYPE, mimeType)
                put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS)
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
                ?: throw IOException("Unable to create download entry")

            try {
                resolver.openOutputStream(uri)?.use { out ->
                    copyBounded(input, out, maxBytes)
                } ?: throw IOException("Unable to open download output stream")

                val finishValues = ContentValues().apply {
                    put(MediaStore.Downloads.IS_PENDING, 0)
                }
                resolver.update(uri, finishValues, null, null)
            } catch (e: Exception) {
                resolver.delete(uri, null, null)
                throw e
            }
        } else {
            // API 26-28: use app-scoped Downloads directory (no legacy storage permission required).
            val dir = activity.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS)
                ?: File(activity.filesDir, "downloads")
            if (!dir.exists() && !dir.mkdirs()) {
                throw IOException("Unable to create downloads directory")
            }
            val canonicalDir = dir.canonicalFile
            val target = resolveUniqueFile(canonicalDir, filename)
            if (!target.canonicalPath.startsWith(canonicalDir.path + File.separator)) {
                throw IOException("Invalid target filename")
            }
            try {
                FileOutputStream(target).use { out ->
                    copyBounded(input, out, maxBytes)
                }
            } catch (e: Exception) {
                target.delete()
                throw e
            }
        }
    }

    private fun resolveUniqueFile(dir: File, filename: String): File {
        var candidate = File(dir, filename)
        if (!candidate.exists()) return candidate

        val dotIdx = filename.lastIndexOf('.')
        val stem = if (dotIdx > 0) filename.substring(0, dotIdx) else filename
        val ext = if (dotIdx > 0) filename.substring(dotIdx) else ""
        for (i in 1..999) {
            candidate = File(dir, "$stem ($i)$ext")
            if (!candidate.exists()) return candidate
        }
        return File(dir, "${stem}_${System.currentTimeMillis()}$ext")
    }

    private fun copyBounded(input: InputStream, output: OutputStream, maxBytes: Long) {
        val buffer = ByteArray(16 * 1024)
        var total = 0L
        while (true) {
            val read = input.read(buffer)
            if (read < 0) break
            total += read
            if (total > maxBytes) {
                throw IOException("File exceeds maximum allowed size")
            }
            output.write(buffer, 0, read)
        }
        output.flush()
    }

    private fun stripDataUrlPrefix(raw: String): String {
        if (!raw.startsWith("data:", ignoreCase = true)) return raw
        val commaIdx = raw.indexOf(',')
        return if (commaIdx >= 0) raw.substring(commaIdx + 1) else raw
    }

    private fun sanitizeFilename(raw: String?): String {
        val cleaned = raw.orEmpty()
            .replace(Regex("[\\u0000-\\u001F\\u007F]"), "")
            .replace('/', '_')
            .replace('\\', '_')
            .replace("..", "_")
            .trim()
        val safe = if (cleaned.isEmpty()) "download" else cleaned
        return if (safe.length > 200) safe.substring(0, 200) else safe
    }

    private fun resolveSafeMimeType(rawMime: String?, filename: String): String {
        val candidate = rawMime?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
        if (candidate.isNotEmpty() && candidate != "*/*" && MIME_REGEX.matches(candidate)) {
            return candidate
        }
        val ext = filename.substringAfterLast('.', "").lowercase(Locale.ROOT)
        if (ext.isNotEmpty()) {
            MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)?.let { return it }
        }
        return "application/octet-stream"
    }

    private fun showToast(message: String) {
        activity.runOnUiThread {
            if (!activity.isFinishing && !activity.isDestroyed) {
                Toast.makeText(activity, message, Toast.LENGTH_SHORT).show()
            }
        }
    }

    companion object {
        private const val MAX_BASE64_DECODED_BYTES = 50L * 1024L * 1024L
        private const val MAX_DOWNLOAD_BYTES = 100L * 1024L * 1024L
        private val MIME_REGEX = Regex("^[a-z0-9!#\$&^_.+-]+/[a-z0-9!#\$&^_.+-]+$")
    }
}
