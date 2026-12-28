package dev.bryfo.mobile.engine

import android.content.Context
import android.content.res.AssetManager
import dev.bryfo.mobile.BuildConfig
import java.io.BufferedOutputStream
import java.io.File
import java.io.FileOutputStream

/**
 * Extracts bundled `assets/web-dist/` static assets into `filesDir/web-dist/` atomically
 * whenever the app version stamp changes. Gracefully returns an empty directory if the
 * asset bundle is omitted in local development builds.
 */
object WebAssetExtractor {

    private const val ASSET_ROOT = "web-dist"
    private const val STAMP_FILENAME = ".bryfo-asset-stamp"

    @Synchronized
    fun ensureExtracted(context: Context): File {
        val appContext = context.applicationContext
        val filesDir = appContext.filesDir
        val targetDir = File(filesDir, ASSET_ROOT)
        val stampFile = File(targetDir, STAMP_FILENAME)
        val expectedStamp = "${BuildConfig.VERSION_NAME}-${BuildConfig.VERSION_CODE}"

        val assetEntries = runCatching { appContext.assets.list(ASSET_ROOT) }.getOrNull()
        if (assetEntries.isNullOrEmpty()) {
            targetDir.mkdirs()
            return targetDir
        }

        val currentStamp = runCatching { stampFile.readText().trim() }.getOrNull()
        if (currentStamp == expectedStamp && File(targetDir, "index.html").isFile) {
            return targetDir
        }

        val stagingDir = File(filesDir, "$ASSET_ROOT.tmp-${System.currentTimeMillis()}")
        val backupDir = File(filesDir, "$ASSET_ROOT.old")
        if (stagingDir.exists()) stagingDir.deleteRecursively()
        if (!stagingDir.mkdirs()) {
            throw IllegalStateException("Failed to create web-dist staging directory")
        }

        try {
            val stagingRoot = stagingDir.canonicalPath + File.separator
            copyAssetTree(appContext.assets, ASSET_ROOT, stagingDir, stagingRoot)
            File(stagingDir, STAMP_FILENAME).writeText(expectedStamp)

            if (backupDir.exists()) backupDir.deleteRecursively()
            val hadTarget = targetDir.exists()
            if (hadTarget && !targetDir.renameTo(backupDir)) {
                throw IllegalStateException("Failed to move existing web-dist aside")
            }
            if (!stagingDir.renameTo(targetDir)) {
                if (hadTarget && backupDir.exists()) {
                    backupDir.renameTo(targetDir)
                }
                throw IllegalStateException("Failed to swap new web-dist into place")
            }
            if (backupDir.exists()) backupDir.deleteRecursively()
        } catch (e: Exception) {
            if (stagingDir.exists()) stagingDir.deleteRecursively()
            throw e
        }

        return targetDir
    }

    private fun copyAssetTree(
        assets: AssetManager,
        assetPath: String,
        destFile: File,
        stagingRoot: String,
    ) {
        val canonicalDest = destFile.canonicalPath
        if (canonicalDest != stagingRoot.trimEnd(File.separatorChar) && !canonicalDest.startsWith(stagingRoot)) {
            throw SecurityException("Refusing to extract asset outside staging dir: $assetPath")
        }

        val children = assets.list(assetPath)
        if (!children.isNullOrEmpty()) {
            if (!destFile.exists() && !destFile.mkdirs()) {
                throw IllegalStateException("Failed to create asset directory: ${destFile.absolutePath}")
            }
            for (child in children) {
                copyAssetTree(assets, "$assetPath/$child", File(destFile, child), stagingRoot)
            }
            return
        }

        if (assetPath.endsWith(".br") || assetPath.endsWith(".gz")) {
            return
        }

        destFile.parentFile?.mkdirs()
        assets.open(assetPath).use { input ->
            BufferedOutputStream(FileOutputStream(destFile), COPY_BUFFER_BYTES).use { output ->
                input.copyTo(output, COPY_BUFFER_BYTES)
            }
        }
    }

    private const val COPY_BUFFER_BYTES = 32 * 1024
}
