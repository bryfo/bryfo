package dev.bryfo.mobile.background

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test

class NotificationPayloadTest {

    @Test
    fun parseMailNewEventWithAllFields() {
        val json = """
            {
              "account_id": "acc-1",
              "thread_id": "thr-42",
              "message_id": "msg-99",
              "from_email": "alice@example.com",
              "subject": "Quarterly \"Report\"\nDraft",
              "snippet": "Please review attached numbers.",
              "unread_count": 3,
              "nested": {"ignored": true}
            }
        """.trimIndent()

        val parsed = NotificationHelper.parseMailEventPayload("mail.new", json)
        assertNotNull(parsed)
        assertEquals("mail.new", parsed?.kind)
        assertEquals("acc-1", parsed?.accountId)
        assertEquals("thr-42", parsed?.threadId)
        assertEquals("msg-99", parsed?.messageId)
        assertEquals("alice@example.com", parsed?.fromEmail)
        assertEquals("Quarterly \"Report\"\nDraft", parsed?.subject)
        assertEquals("Please review attached numbers.", parsed?.snippet)
        assertEquals("", parsed?.otpCode)
    }

    @Test
    fun parseMailOtpEventWithCode() {
        val json = """
            {
              "account_id": "acc-2",
              "thread_id": "thr-77",
              "message_id": "msg-88",
              "from_email": "security@example.com",
              "subject": "Your login code",
              "otp_code": "482910"
            }
        """.trimIndent()

        val parsed = NotificationHelper.parseMailEventPayload("mail.otp", json)
        assertNotNull(parsed)
        assertEquals("mail.otp", parsed?.kind)
        assertEquals("482910", parsed?.otpCode)
        assertEquals("thr-77", parsed?.threadId)
        assertEquals("security@example.com", parsed?.fromEmail)
    }

    @Test
    fun parseMailOtpRejectsBlankOrMissingCode() {
        assertNull(NotificationHelper.parseMailEventPayload("mail.otp", """{"thread_id":"t1"}"""))
        assertNull(NotificationHelper.parseMailEventPayload("mail.otp", """{"thread_id":"t1","otp_code":"   "}"""))
    }

    @Test
    fun parseRejectsUnknownKindAndMalformedJson() {
        assertNull(NotificationHelper.parseMailEventPayload("engine.paused", """{"reason":"bg"}"""))
        assertNull(NotificationHelper.parseMailEventPayload("mail.new", ""))
        assertNull(NotificationHelper.parseMailEventPayload("mail.new", "[]"))
        assertNull(NotificationHelper.parseMailEventPayload("mail.new", """{"subject": "unterminated"""))
        assertNull(NotificationHelper.parseMailEventPayload("mail.new", """{"subject":"ok"} trailing"""))
    }

    @Test
    fun parseHandlesUnicodeEscapesAndControlSanitization() {
        val json = """{"from_email":"bob@example.com","subject":"Code \u2014 OK","snippet":"Line1\r\nLine2"}"""
        val parsed = NotificationHelper.parseMailEventPayload("mail.new", json)
        assertNotNull(parsed)
        assertEquals("Code — OK", parsed?.subject)
        assertEquals("Line1 Line2", NotificationHelper.sanitizeLine(parsed?.snippet.orEmpty()))
    }

    @Test
    fun buildThreadTargetUrlEncodesQuery() {
        assertEquals("/?thread=thr%2F1%202", NotificationHelper.buildThreadTargetUrl("thr/1 2"))
        assertNull(NotificationHelper.buildThreadTargetUrl("   "))
    }
}
