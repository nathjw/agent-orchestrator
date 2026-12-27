package io.aoagents.android

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import java.io.ByteArrayOutputStream
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.io.FileNotFoundException
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

private const val ALIAS = "ao.hosts.v1"

internal fun deviceKey(): SecretKey {
    val provider = "AndroidKeyStore"
    val store = KeyStore.getInstance(provider).apply { load(null) }
    return store.getKey(ALIAS, null) as? SecretKey ?: KeyGenerator.getInstance("AES", provider).run {
        init(KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build())
        generateKey()
    }
}

internal class SecureStore(context: Context) : HostStore {
    private val file = AtomicFile(File(context.noBackupFilesDir, "hosts.v1"))
    private val key = deviceKey()
    private val codec = RegistryCipher(key)
    override val draftFiles = DraftFiles(File(context.noBackupFilesDir, "drafts.v1"), key)

    override fun read(): RegistryState {
        val bytes = try {
            file.readFully()
        } catch (error: FileNotFoundException) {
            if (file.baseFile.exists()) throw error
            return RegistryState()
        }
        return codec.open(bytes).also(draftFiles::sweep)
    }

    override fun write(state: RegistryState) {
        val bytes = codec.seal(state)
        try {
            val output = file.startWrite()
            try {
                output.write(bytes)
                file.finishWrite(output)
            } catch (error: Exception) {
                file.failWrite(output)
                throw error
            }
            // AtomicFile can report a failed rename only to logcat.
            check(file.readFully().contentEquals(bytes))
        } catch (error: Exception) {
            // Reclaim failed writes only after verifying which index survived.
            // If even the read fails, startup recovery will do this instead.
            val durable = runCatching { file.readFully() }.getOrNull()
            if (durable != null && durable.contentEquals(bytes)) return
            if (durable != null) runCatching { draftFiles.sweep(codec.open(durable)) }
            throw error
        }
    }
}

internal class RegistryCipher(private val key: SecretKey) {
    fun seal(state: RegistryState): ByteArray {
        val buffer = ByteArrayOutputStream()
        DataOutputStream(buffer).use { stream ->
            stream.writeUTF(state.active)
            stream.writeInt(state.hosts.size)
            for (host in state.hosts) {
                for (field in listOf(host.handle, host.label, host.address, host.identity, host.token)) stream.writeUTF(field)
            }
            // Optional tail keeps existing v1 pairings readable. Drafts and
            // credentials are removed together by one atomic registry write.
            for (host in state.hosts) {
                val bytes = host.workspace.toByteArray()
                stream.writeInt(bytes.size)
                stream.write(bytes)
            }
            if (state.editor != null || state.hosts.any { it.drafts.isNotEmpty() }) {
                stream.writeUTF(state.editor?.handle.orEmpty())
                stream.writeUTF(state.editor?.view.orEmpty())
                for (host in state.hosts) {
                    stream.writeInt(host.drafts.size)
                    for ((name, ref) in host.drafts) {
                        val bytes = name.toByteArray()
                        stream.writeInt(bytes.size)
                        stream.write(bytes)
                        stream.writeUTF(ref.file)
                        stream.writeInt(ref.size)
                    }
                }
            }
        }
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key)
        check(cipher.iv.size == 12)
        return cipher.iv + cipher.doFinal(buffer.toByteArray())
    }

    fun open(bytes: ByteArray): RegistryState {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, bytes, 0, 12))
        return DataInputStream(cipher.doFinal(bytes, 12, bytes.size - 12).inputStream()).use { stream ->
            val active = stream.readUTF()
            val hosts = List(stream.readInt()) {
                Host(stream.readUTF(), stream.readUTF(), stream.readUTF(), stream.readUTF(), stream.readUTF())
            }
            if (stream.available() == 0) return@use RegistryState(hosts, active)
            val restored = hosts.map { host ->
                val size = stream.readInt()
                require(size in 0..(MAX_WORKSPACE * 4))
                host.updated(workspace = ByteArray(size).also { stream.readFully(it) }.decodeToString())
            }
            val editor = if (stream.available() == 0) null else HostEditor(stream.readUTF(), stream.readUTF())
            if (stream.available() == 0) return@use RegistryState(restored, active, editor)
            val indexed = restored.map { host ->
                val fields = mutableMapOf<String, DraftRef>()
                repeat(stream.readInt().also { require(it in 0..MAX_FIELDS) }) {
                    val size = stream.readInt().also { require(it in 1..MAX_PATCH * 4) }
                    val name = ByteArray(size).also { stream.readFully(it) }.decodeToString()
                    fields[name] = DraftRef(stream.readUTF(), stream.readInt())
                }
                host.updated(drafts = fields)
            }
            RegistryState(indexed, active, editor)
        }
    }
}
