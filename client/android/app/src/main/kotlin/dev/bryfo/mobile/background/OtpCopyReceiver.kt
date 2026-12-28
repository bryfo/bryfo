package dev.bryfo.mobile.background

import android.content.BroadcastReceiver
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.PersistableBundle
import android.widget.Toast
import androidx.core.app.NotificationManagerCompat
import dev.bryfo.mobile.R

/**
 * Handles the "Copy code" action button on OTP notifications.
 * Marks clipboard entries as sensitive on Android 13+ (API 33+) so the OS
 * hides plaintext verification codes from clipboard preview overlays.
 */
class OtpCopyReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action != ACTION_COPY_OTP) return

        val otpCode = intent.getStringExtra(EXTRA_OTP_CODE)?.trim().orEmpty()
        if (otpCode.isEmpty()) return

        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
            ?: return

        val clip = ClipData.newPlainText("Verification code", otpCode)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            clip.description.extras = PersistableBundle().apply {
                putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true)
            }
        }
        clipboard.setPrimaryClip(clip)

        Toast.makeText(
            context,
            context.getString(R.string.notification_otp_copied),
            Toast.LENGTH_SHORT,
        ).show()

        val notificationId = intent.getIntExtra(EXTRA_NOTIFICATION_ID, -1)
        if (notificationId != -1) {
            NotificationManagerCompat.from(context).cancel(notificationId)
        }
    }

    companion object {
        const val ACTION_COPY_OTP = "dev.bryfo.mobile.ACTION_COPY_OTP"
        const val EXTRA_OTP_CODE = "otp_code"
        const val EXTRA_NOTIFICATION_ID = "notification_id"
    }
}
