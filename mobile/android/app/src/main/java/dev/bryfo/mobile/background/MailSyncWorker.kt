package dev.bryfo.mobile.background

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import dev.bryfo.mobile.BryfoApp
import dev.bryfo.mobile.workspace.WorkspaceKind
import kotlinx.coroutines.CancellationException
import java.util.concurrent.TimeUnit

/**
 * Periodic WorkManager job that wakes the embedded Go/SQLite engine to run an
 * incremental IMAP sync pass for Local Mode and emit local notifications for
 * incoming messages and one-time verification codes.
 */
class MailSyncWorker(
    appContext: Context,
    params: WorkerParameters,
) : CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result {
        val app = applicationContext as? BryfoApp ?: return Result.success()

        // Cold background wakes may execute before UI loads DataStore state.
        if (app.workspaceStore.workspaces.value.isEmpty()) {
            runCatching { app.workspaceStore.load() }
        }
        val hasLocalWorkspace = app.workspaceStore.workspaces.value.any {
            it.kind == WorkspaceKind.LOCAL
        }
        if (!hasLocalWorkspace) {
            return Result.success()
        }

        val engine = app.localEngineHost
        return try {
            if (!engine.isRunning()) {
                engine.start()
            }
            engine.syncNowForBackground()
            Result.success()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            if (runAttemptCount < MAX_RETRY_ATTEMPTS) {
                Result.retry()
            } else {
                Result.failure()
            }
        }
    }

    companion object {
        const val UNIQUE_WORK_NAME = "bryfo_local_mail_sync"
        private const val ONE_TIME_WORK_NAME = "bryfo_local_mail_sync_once"
        private const val MIN_PERIODIC_MINUTES = 15
        private const val MAX_RETRY_ATTEMPTS = 3

        fun schedule(context: Context, intervalMinutes: Int, wifiOnly: Boolean) {
            if (intervalMinutes <= 0) {
                cancel(context)
                return
            }

            val clampedMinutes = maxOf(MIN_PERIODIC_MINUTES, intervalMinutes).toLong()
            val constraints = Constraints.Builder()
                .setRequiredNetworkType(
                    if (wifiOnly) NetworkType.UNMETERED else NetworkType.CONNECTED,
                )
                .setRequiresBatteryNotLow(true)
                .build()

            val request = PeriodicWorkRequestBuilder<MailSyncWorker>(
                clampedMinutes,
                TimeUnit.MINUTES,
            )
                .setConstraints(constraints)
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 1, TimeUnit.MINUTES)
                .build()

            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                UNIQUE_WORK_NAME,
                ExistingPeriodicWorkPolicy.UPDATE,
                request,
            )
        }

        fun cancel(context: Context) {
            WorkManager.getInstance(context).cancelUniqueWork(UNIQUE_WORK_NAME)
        }

        fun runOnceNow(context: Context) {
            val constraints = Constraints.Builder()
                .setRequiredNetworkType(NetworkType.CONNECTED)
                .build()

            val request = OneTimeWorkRequestBuilder<MailSyncWorker>()
                .setConstraints(constraints)
                .build()

            WorkManager.getInstance(context).enqueueUniqueWork(
                ONE_TIME_WORK_NAME,
                ExistingWorkPolicy.KEEP,
                request,
            )
        }
    }
}
