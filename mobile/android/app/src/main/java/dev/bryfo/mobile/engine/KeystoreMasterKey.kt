package dev.bryfo.mobile.engine

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.io.File
import java.io.FileOutputStream
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Manages the per-install encryption key passed to `mobilecore` (`CREDENTIALS_ENCRYPTION_KEYS`).
 *
 * The raw 32-byte key (`v1:<base64>`) is wrapped by an AES-256-GCM key stored in
 * `AndroidKeyStore` under [KEY_ALIAS] and persisted to `<dataDir>/master.key.enc`.
 *
 * **Fail-closed invariant**: if `master.key.enc` already exists on disk and cannot be unlocked
 * by Android Keystore or fails validation, this object throws [IllegalStateException] and
 * NEVER overwrites, deletes, or regenerates the existing key file.
 */
object KeystoreMasterKey {

    private const val KEYSTORE_PROVIDER = "AndroidKeyStore"
    private const val KEY_ALIAS = "bryfo_local_master_key_v1"
    private const val CIPHER_TRANSFORMATION = "AES/GCM/NoPadding"
    private const val GCM_TAG_BITS = 128
    private const val FILE_FORMAT_VERSION: Byte = 1
    const val MASTER_KEY_FILENAME = "master.key.enc"
    private const val KEY_BYTES_LENGTH = 32
    private const val KEY_PREFIX = "v1:"

    @Synchronized
    fun getOrCreate(dataDir: File): String {
        if (!dataDir.exists() && !dataDir.mkdirs()) {
            throw IllegalStateException("Failed to create local data directory: ${dataDir.absolutePath}")
        }
        val keyFile = File(dataDir, MASTER_KEY_FILENAME)
        if (keyFile.exists()) {
            return unlockExistingKey(keyFile)
        }
        return createAndPersistNewKey(keyFile)
    }

    private fun unlockExistingKey(keyFile: File): String {
        val secretKey = loadExistingKeystoreKey()
            ?: throw IllegalStateException(
                "Android Keystore key '$KEY_ALIAS' is missing, but existing encrypted local data " +
                    "(${keyFile.name}) was found. Refusing to overwrite or regenerate the master key.",
            )

        val blob = try {
            keyFile.readBytes()
        } catch (e: Exception) {
            throw IllegalStateException(
                "Failed to read existing local master key file (${keyFile.name}). " +
                    "Refusing to overwrite existing local data.",
                e,
            )
        }

        if (blob.size < 3 || blob[0] != FILE_FORMAT_VERSION) {
            throw IllegalStateException(
                "Existing local master key file (${keyFile.name}) has an unrecognized format. " +
                    "Refusing to overwrite existing local data.",
            )
        }

        val ivLen = blob[1].toInt() and 0xFF
        if (ivLen < 12 || blob.size <= 2 + ivLen + 16) {
            throw IllegalStateException(
                "Existing local master key file (${keyFile.name}) is truncated or corrupt. " +
                    "Refusing to overwrite existing local data.",
            )
        }

        val iv = blob.copyOfRange(2, 2 + ivLen)
        val ciphertext = blob.copyOfRange(2 + ivLen, blob.size)

        val plaintext = try {
            val cipher = Cipher.getInstance(CIPHER_TRANSFORMATION)
            cipher.init(Cipher.DECRYPT_MODE, secretKey, GCMParameterSpec(GCM_TAG_BITS, iv))
            cipher.doFinal(ciphertext)
        } catch (e: Exception) {
            throw IllegalStateException(
                "Android Keystore could not unlock existing local data (${keyFile.name}). " +
                    "Refusing to overwrite or regenerate the master key.",
                e,
            )
        }

        val decoded = String(plaintext, StandardCharsets.UTF_8)
        validateKeySpec(decoded)
        return decoded
    }

    private fun createAndPersistNewKey(keyFile: File): String {
        val secretKey = loadExistingKeystoreKey() ?: generateKeystoreKey()
        val keySpec = generateV1KeySpec()
        val plaintext = keySpec.toByteArray(StandardCharsets.UTF_8)

        val cipher = Cipher.getInstance(CIPHER_TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, secretKey)
        val iv = cipher.iv
        val ciphertext = cipher.doFinal(plaintext)

        if (iv.size > 255) {
            throw IllegalStateException("Unexpected GCM IV length: ${iv.size}")
        }

        val outBytes = ByteArray(2 + iv.size + ciphertext.size)
        outBytes[0] = FILE_FORMAT_VERSION
        outBytes[1] = iv.size.toByte()
        System.arraycopy(iv, 0, outBytes, 2, iv.size)
        System.arraycopy(ciphertext, 0, outBytes, 2 + iv.size, ciphertext.size)

        val tmpFile = File(keyFile.parentFile, "$MASTER_KEY_FILENAME.tmp")
        FileOutputStream(tmpFile).use { fos ->
            fos.write(outBytes)
            fos.fd.sync()
        }
        if (keyFile.exists()) {
            tmpFile.delete()
            throw IllegalStateException(
                "Existing local master key file (${keyFile.name}) appeared concurrently. " +
                    "Refusing to overwrite existing local data.",
            )
        }
        if (!tmpFile.renameTo(keyFile)) {
            tmpFile.delete()
            throw IllegalStateException("Failed to atomically persist ${keyFile.name}")
        }
        return keySpec
    }

    private fun validateKeySpec(spec: String) {
        if (!spec.startsWith(KEY_PREFIX)) {
            throw IllegalStateException(
                "Decrypted local master key does not have expected 'v1:' prefix. " +
                    "Refusing to unlock or overwrite existing local data.",
            )
        }
        val b64 = spec.removePrefix(KEY_PREFIX)
        val raw = try {
            Base64.decode(b64, Base64.NO_WRAP)
        } catch (e: Exception) {
            throw IllegalStateException(
                "Decrypted local master key is not valid Base64. " +
                    "Refusing to overwrite existing local data.",
                e,
            )
        }
        if (raw.size != KEY_BYTES_LENGTH || raw.all { it == 0.toByte() }) {
            throw IllegalStateException(
                "Decrypted local master key failed length or non-zero validation. " +
                    "Refusing to overwrite existing local data.",
            )
        }
    }

    private fun generateV1KeySpec(): String {
        val random = SecureRandom()
        val raw = ByteArray(KEY_BYTES_LENGTH)
        do {
            random.nextBytes(raw)
        } while (raw.all { it == 0.toByte() })
        return KEY_PREFIX + Base64.encodeToString(raw, Base64.NO_WRAP)
    }

    private fun loadExistingKeystoreKey(): SecretKey? {
        val ks = KeyStore.getInstance(KEYSTORE_PROVIDER).apply { load(null) }
        val entry = ks.getEntry(KEY_ALIAS, null) as? KeyStore.SecretKeyEntry ?: return null
        return entry.secretKey
    }

    private fun generateKeystoreKey(): SecretKey {
        val keyGen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE_PROVIDER)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setKeySize(256)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setRandomizedEncryptionRequired(true)
            .build()
        keyGen.init(spec)
        return keyGen.generateKey()
    }
}
