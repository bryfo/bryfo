-- Persist resolved OTP code and AI/tier settlement state per message.
ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS otp_code TEXT,
    ADD COLUMN IF NOT EXISTS otp_checked BOOLEAN NOT NULL DEFAULT FALSE;
