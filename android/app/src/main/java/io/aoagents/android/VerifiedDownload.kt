package io.aoagents.android

import okio.BufferedSource
import okio.ByteString.Companion.toByteString
import java.io.IOException
import java.io.RandomAccessFile
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

// A temporary file failure must not invalidate the pairing registry.
internal inline fun <T> fileAccess(action: () -> T): T = try {
    action()
} catch (e: Failure) {
    if (e.status == Status.STORAGE) fail(Status.FILE_STORAGE)
    throw e
} catch (_: IOException) {
    fail(Status.FILE_STORAGE)
}

// Caller owns a fresh, unlinked descriptor and the endpoint's identity checks.
// The file is usable only after this returns. Never allocate from a wire size.
internal fun verifyDownload(file: RandomAccessFile, source: BufferedSource, work: Work,
    expectedBytes: Long, fingerprint: String, progress: ((Long) -> Unit)? = null) {
    work.check()
    val digest = MessageDigest.getInstance("SHA-256")
    val buffer = ByteArray(32768)
    var size = 0L
    var last = System.nanoTime()
    while (size < expectedBytes) {
        work.check()
        val n = source.read(buffer, 0, minOf(buffer.size.toLong(), expectedBytes - size).toInt())
        if (n <= 0) fail(Status.STALE)
        fileAccess { file.write(buffer, 0, n) }
        digest.update(buffer, 0, n)
        size += n
        if (progress != null && System.nanoTime() - last >= TimeUnit.MILLISECONDS.toNanos(500)) {
            progress(size)
            last = System.nanoTime()
        }
    }
    work.check()
    if (size != expectedBytes || !source.exhausted() || digest.digest().toByteString().hex() != fingerprint) fail(Status.STALE)
    work.check()
}
