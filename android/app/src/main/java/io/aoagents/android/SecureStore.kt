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
    private val codec = RegistryCipher(deviceKey())

    override fun read(): RegistryState {
        val bytes = try {
            file.readFully()
        } catch (error: FileNotFoundException) {
            if (file.baseFile.exists()) throw error
            return RegistryState()
        }
        return codec.open(bytes)
    }

    override fun write(state: RegistryState) {
        val bytes = codec.seal(state)
        val output = file.startWrite()
        try {
            output.write(bytes)
            file.finishWrite(output)
            // AtomicFile can report a failed rename only to logcat.
            check(file.readFully().contentEquals(bytes))
        } catch (error: Exception) {
            file.failWrite(output)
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
            state.editor?.let {
                stream.writeUTF(it.handle)
                stream.writeUTF(it.view)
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
            RegistryState(restored, active, editor)
        }
    }
}
