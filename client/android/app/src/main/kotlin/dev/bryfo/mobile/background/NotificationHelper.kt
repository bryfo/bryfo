package dev.bryfo.mobile.background

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import dev.bryfo.mobile.MainActivity
import dev.bryfo.mobile.R
import java.net.URLEncoder

/**
 * Pure JVM representation of a structured mail event emitted by `mobilecore`.
 */
data class ParsedMailEvent(
    val kind: String,
    val accountId: String = "",
    val threadId: String = "",
    val messageId: String = "",
    val fromEmail: String = "",
    val subject: String = "",
    val snippet: String = "",
    val otpCode: String = "",
)

/**
 * Creates Android notification channels and renders local notifications for
 * embedded Go engine events (`mail.new`, `mail.otp`) as well as generic alerts.
 */
class NotificationHelper(private val context: Context) {

    fun ensureChannels() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            ?: return

        val mailNewChannel = NotificationChannel(
            CHANNEL_MAIL_NEW,
            context.getString(R.string.notification_channel_mail_name),
            NotificationManager.IMPORTANCE_DEFAULT,
        ).apply {
            description = context.getString(R.string.notification_channel_mail_desc)
            lockscreenVisibility = Notification.VISIBILITY_PRIVATE
        }

        val mailOtpChannel = NotificationChannel(
            CHANNEL_MAIL_OTP,
            context.getString(R.string.notification_channel_otp_name),
            NotificationManager.IMPORTANCE_HIGH,
        ).apply {
            description = context.getString(R.string.notification_channel_otp_desc)
            lockscreenVisibility = Notification.VISIBILITY_PRIVATE
        }

        manager.createNotificationChannels(listOf(mailNewChannel, mailOtpChannel))
    }

    fun handleEngineEvent(kind: String, payloadJson: String) {
        val event = parseMailEventPayload(kind, payloadJson) ?: return
        ensureChannels()
        if (!canPostNotifications()) return

        val targetUrl = buildThreadTargetUrl(event.threadId)
        val notificationId = stableNotificationId(event)

        when (event.kind) {
            KIND_MAIL_OTP -> postOtpNotification(event, notificationId, targetUrl)
            KIND_MAIL_NEW -> postNewMailNotification(event, notificationId, targetUrl)
        }
    }

    fun showNotification(
        title: String,
        body: String,
        targetUrl: String? = null,
        otpCode: String? = null,
    ) {
        ensureChannels()
        if (!canPostNotifications()) return

        val cleanOtp = otpCode?.trim().orEmpty()
        if (cleanOtp.isNotEmpty()) {
            val event = ParsedMailEvent(
                kind = KIND_MAIL_OTP,
                fromEmail = title,
                subject = body,
                otpCode = cleanOtp,
            )
            postOtpNotification(event, stableHash("otp|$cleanOtp|$title|$body"), targetUrl)
            return
        }

        showSimpleNotification(title, body, targetUrl)
    }

    fun showSimpleNotification(title: String, body: String, targetUrl: String? = null) {
        ensureChannels()
        if (!canPostNotifications()) return

        val safeTitle = sanitizeLine(title).ifBlank { "Bryfo" }
        val safeBody = sanitizeLine(body)
        val notificationId = stableHash("simple|$safeTitle|$safeBody")

        val builder = NotificationCompat.Builder(context, CHANNEL_MAIL_NEW)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(safeTitle)
            .setContentText(safeBody)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .setAutoCancel(true)
            .setContentIntent(buildOpenAppPendingIntent(notificationId, targetUrl))

        if (safeBody.length > 60) {
            builder.setStyle(NotificationCompat.BigTextStyle().bigText(safeBody))
        }

        notifySafely(notificationId, builder.build())
    }

    private fun postOtpNotification(
        event: ParsedMailEvent,
        notificationId: Int,
        targetUrl: String?,
    ) {
        val detail = listOf(event.fromEmail, event.subject)
            .map(::sanitizeLine)
            .filter { it.isNotBlank() }
            .joinToString(" — ")
            .ifBlank { "One-time code received" }

        val copyIntent = Intent(context, OtpCopyReceiver::class.java).apply {
            action = OtpCopyReceiver.ACTION_COPY_OTP
            putExtra(OtpCopyReceiver.EXTRA_OTP_CODE, event.otpCode)
            putExtra(OtpCopyReceiver.EXTRA_NOTIFICATION_ID, notificationId)
        }
        val copyPendingIntent = PendingIntent.getBroadcast(
            context,
            notificationId,
            copyIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val publicFallback = NotificationCompat.Builder(context, CHANNEL_MAIL_OTP)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle("Verification code received")
            .setContentText("Unlock device to view or copy code")
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .build()

        val notification = NotificationCompat.Builder(context, CHANNEL_MAIL_OTP)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle("Verification code: ${sanitizeLine(event.otpCode)}")
            .setContentText(detail)
            .setStyle(NotificationCompat.BigTextStyle().bigText(detail))
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(publicFallback)
            .setAutoCancel(true)
            .setContentIntent(buildOpenAppPendingIntent(notificationId, targetUrl))
            .addAction(0, context.getString(R.string.notification_action_copy_otp), copyPendingIntent)
            .build()

        notifySafely(notificationId, notification)
    }

    private fun postNewMailNotification(
        event: ParsedMailEvent,
        notificationId: Int,
        targetUrl: String?,
    ) {
        val title = sanitizeLine(event.fromEmail).ifBlank { "New email" }
        val subject = sanitizeLine(event.subject)
        val snippet = sanitizeLine(event.snippet)
        val body = subject.ifBlank { snippet.ifBlank { "You have a new message" } }

        val builder = NotificationCompat.Builder(context, CHANNEL_MAIL_NEW)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(body)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .setCategory(NotificationCompat.CATEGORY_EMAIL)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setAutoCancel(true)
            .setContentIntent(buildOpenAppPendingIntent(notificationId, targetUrl))

        if (snippet.isNotBlank() && subject.isNotBlank()) {
            builder.setStyle(NotificationCompat.BigTextStyle().bigText("$subject\n$snippet"))
        } else if (body.length > 60) {
            builder.setStyle(NotificationCompat.BigTextStyle().bigText(body))
        }

        notifySafely(notificationId, builder.build())
    }

    private fun buildOpenAppPendingIntent(requestCode: Int, targetUrl: String?): PendingIntent {
        val intent = Intent(context, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or
                Intent.FLAG_ACTIVITY_CLEAR_TOP or
                Intent.FLAG_ACTIVITY_SINGLE_TOP
            if (!targetUrl.isNullOrBlank()) {
                putExtra(EXTRA_TARGET_URL, targetUrl)
            }
        }
        return PendingIntent.getActivity(
            context,
            requestCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun canPostNotifications(): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val granted = ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) return false
        }
        return NotificationManagerCompat.from(context).areNotificationsEnabled()
    }

    private fun notifySafely(notificationId: Int, notification: Notification) {
        try {
            NotificationManagerCompat.from(context).notify(notificationId, notification)
        } catch (_: SecurityException) {
            // Permission may have been revoked between check and notify.
        }
    }

    companion object {
        const val CHANNEL_MAIL_NEW = "bryfo_mail_new"
        const val CHANNEL_MAIL_OTP = "bryfo_mail_otp"
        const val EXTRA_TARGET_URL = "bryfo_target_url"

        private const val KIND_MAIL_NEW = "mail.new"
        private const val KIND_MAIL_OTP = "mail.otp"

        /**
         * Parses a `mobilecore` event payload into [ParsedMailEvent] without
         * relying on Android framework `org.json` so JVM unit tests run directly.
         */
        fun parseMailEventPayload(kind: String, payloadJson: String): ParsedMailEvent? {
            val normalizedKind = kind.trim()
            if (normalizedKind != KIND_MAIL_NEW && normalizedKind != KIND_MAIL_OTP) {
                return null
            }
            if (payloadJson.isBlank()) return null

            val fields = parseFlatJsonObject(payloadJson) ?: return null
            val accountId = fields["account_id"].orEmpty().trim()
            val threadId = fields["thread_id"].orEmpty().trim()
            val messageId = fields["message_id"].orEmpty().trim()
            val fromEmail = fields["from_email"].orEmpty().trim()
            val subject = fields["subject"].orEmpty().trim()
            val snippet = fields["snippet"].orEmpty().trim()
            val otpCode = fields["otp_code"].orEmpty().trim()

            if (normalizedKind == KIND_MAIL_OTP && otpCode.isEmpty()) {
                return null
            }

            return ParsedMailEvent(
                kind = normalizedKind,
                accountId = accountId,
                threadId = threadId,
                messageId = messageId,
                fromEmail = fromEmail,
                subject = subject,
                snippet = snippet,
                otpCode = otpCode,
            )
        }

        internal fun buildThreadTargetUrl(threadId: String): String? {
            val clean = threadId.trim()
            if (clean.isEmpty()) return null
            val encoded = URLEncoder.encode(clean, Charsets.UTF_8.name()).replace("+", "%20")
            return "/?thread=$encoded"
        }

        internal fun sanitizeLine(raw: String): String {
            if (raw.isEmpty()) return ""
            val sb = StringBuilder(raw.length)
            var lastWasSpace = false
            for (ch in raw) {
                if (ch == '\r' || ch == '\n' || ch == '\t' || ch < ' ') {
                    if (!lastWasSpace && sb.isNotEmpty()) {
                        sb.append(' ')
                        lastWasSpace = true
                    }
                } else if (ch == ' ') {
                    if (!lastWasSpace && sb.isNotEmpty()) {
                        sb.append(' ')
                        lastWasSpace = true
                    }
                } else {
                    sb.append(ch)
                    lastWasSpace = false
                }
            }
            return sb.toString().trim()
        }

        private fun stableNotificationId(event: ParsedMailEvent): Int {
            val key = event.messageId.ifBlank {
                event.threadId.ifBlank {
                    event.otpCode.ifBlank { "${event.fromEmail}|${event.subject}" }
                }
            }
            return stableHash("${event.kind}|$key")
        }

        private fun stableHash(input: String): Int {
            var hash = 0x811c9dc5.toInt()
            for (ch in input) {
                hash = hash xor ch.code
                hash *= 0x01000193
            }
            return (hash and 0x7fffffff).let { if (it == 0) 1 else it }
        }

        /**
         * Minimal RFC 8259 JSON object parser capturing top-level string fields
         * while safely skipping nested objects, arrays, numbers, booleans, and nulls.
         */
        private fun parseFlatJsonObject(input: String): Map<String, String>? {
            val cursor = JsonCursor(input)
            cursor.skipWs()
            if (!cursor.consume('{')) return null

            val result = mutableMapOf<String, String>()
            cursor.skipWs()
            if (cursor.peek() == '}') {
                cursor.pos++
                cursor.skipWs()
                return if (cursor.isEof()) result else null
            }

            while (true) {
                cursor.skipWs()
                val key = cursor.readString() ?: return null
                cursor.skipWs()
                if (!cursor.consume(':')) return null
                cursor.skipWs()

                when (cursor.peek()) {
                    '"' -> {
                        val value = cursor.readString() ?: return null
                        result[key] = value
                    }
                    null -> return null
                    else -> if (!cursor.skipValue()) return null
                }

                cursor.skipWs()
                when (cursor.peek()) {
                    ',' -> cursor.pos++
                    '}' -> {
                        cursor.pos++
                        cursor.skipWs()
                        return if (cursor.isEof()) result else null
                    }
                    else -> return null
                }
            }
        }

        private class JsonCursor(private val src: String) {
            var pos = 0

            fun isEof(): Boolean = pos >= src.length
            fun peek(): Char? = if (pos < src.length) src[pos] else null

            fun consume(expected: Char): Boolean {
                if (peek() != expected) return false
                pos++
                return true
            }

            fun skipWs() {
                while (pos < src.length) {
                    when (src[pos]) {
                        ' ', '\t', '\r', '\n' -> pos++
                        else -> return
                    }
                }
            }

            fun readString(): String? {
                if (!consume('"')) return null
                val sb = StringBuilder()
                while (pos < src.length) {
                    val ch = src[pos++]
                    when {
                        ch == '"' -> return sb.toString()
                        ch == '\\' -> {
                            if (pos >= src.length) return null
                            when (val esc = src[pos++]) {
                                '"', '\\', '/' -> sb.append(esc)
                                'b' -> sb.append('\b')
                                'f' -> sb.append('\u000C')
                                'n' -> sb.append('\n')
                                'r' -> sb.append('\r')
                                't' -> sb.append('\t')
                                'u' -> {
                                    if (pos + 4 > src.length) return null
                                    val hex = src.substring(pos, pos + 4)
                                    val code = hex.toIntOrNull(16) ?: return null
                                    sb.append(code.toChar())
                                    pos += 4
                                }
                                else -> return null
                            }
                        }
                        ch < ' ' -> return null
                        else -> sb.append(ch)
                    }
                }
                return null
            }

            fun skipValue(): Boolean {
                skipWs()
                return when (val ch = peek()) {
                    null -> false
                    '"' -> readString() != null
                    '{' -> skipObject()
                    '[' -> skipArray()
                    't' -> matchLiteral("true")
                    'f' -> matchLiteral("false")
                    'n' -> matchLiteral("null")
                    else -> if (ch == '-' || ch in '0'..'9') skipNumber() else false
                }
            }

            private fun skipObject(): Boolean {
                if (!consume('{')) return false
                skipWs()
                if (consume('}')) return true
                while (true) {
                    skipWs()
                    if (readString() == null) return false
                    skipWs()
                    if (!consume(':')) return false
                    if (!skipValue()) return false
                    skipWs()
                    when (peek()) {
                        ',' -> pos++
                        '}' -> {
                            pos++
                            return true
                        }
                        else -> return false
                    }
                }
            }

            private fun skipArray(): Boolean {
                if (!consume('[')) return false
                skipWs()
                if (consume(']')) return true
                while (true) {
                    if (!skipValue()) return false
                    skipWs()
                    when (peek()) {
                        ',' -> pos++
                        ']' -> {
                            pos++
                            return true
                        }
                        else -> return false
                    }
                }
            }

            private fun matchLiteral(literal: String): Boolean {
                if (!src.startsWith(literal, pos)) return false
                pos += literal.length
                return true
            }

            private fun skipNumber(): Boolean {
                val start = pos
                if (peek() == '-') pos++
                if (peek() == '0') {
                    pos++
                } else {
                    if (peek() !in '1'..'9') return false
                    while (peek() in '0'..'9') pos++
                }
                if (peek() == '.') {
                    pos++
                    if (peek() !in '0'..'9') return false
                    while (peek() in '0'..'9') pos++
                }
                if (peek() == 'e' || peek() == 'E') {
                    pos++
                    if (peek() == '+' || peek() == '-') pos++
                    if (peek() !in '0'..'9') return false
                    while (peek() in '0'..'9') pos++
                }
                return pos > start
            }
        }
    }
}
