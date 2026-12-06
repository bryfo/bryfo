-- Explicit OTP-Token header or HTML one-time-code value, normalized at ingest.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS otp_hint TEXT;
