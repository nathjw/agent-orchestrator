package io.aoagents.android

import okhttp3.HttpUrl
import okio.Buffer
import okio.ByteString.Companion.encodeUtf8
import java.io.RandomAccessFile

// The native preview request fixes the owner route, version and digest (or
// reviewed attachment identity). No paths or names select a member.
internal class ArchiveOrigin(val host: Host, val url: HttpUrl, val spec: Preview) {
    fun matches(other: ArchiveOrigin) = host.matchesPairing(other.host) && url == other.url && spec == other.spec

    fun authorize(original: Operation) {
        val preview = original.attachment ?: original.original?.let {
            Preview(it.path, 0, it.fingerprint, it.size.toInt())
        }
        if (preview != spec || (original.legacyQueueRead() ?: original).url != url) fail(Status.STALE)
    }
}

internal class ArchiveDownload(val archive: ZipArchive, private val work: Work, host: Host, fields: Map<*, *>) :
    DownloadSource, AutoCloseable {
    private val origin = archive.snapshot.origin ?: fail(Status.STALE)
    private val original = ArtifactDownload(host, work, fields["original"] as Map<*, *>)
    private val entry = fields["entry"] as? String
    private val selected = entry?.let(archive::selection)
    private val name = selected?.first ?: origin.spec.name.substringAfterLast('/')
    override val size = selected?.second ?: original.size

    init {
        val keys = setOf("kind", "archive", "original", "name", "bytes")
        require(fields.keys == (if (entry == null) keys else keys + "entry"))
        require(fields["name"] == name && fields["bytes"] == size.toDouble())
        if (!origin.host.matchesPairing(host)) fail(Status.STALE)
        origin.authorize(original.operation)
        archive.snapshot.retain()
    }

    override fun verify(): String {
        val suggestion = original.verify()
        return if (entry == null) suggestion else suggestedName(name, null)
    }

    override fun stage(file: RandomAccessFile, progress: (Long) -> Unit) {
        if (entry == null) copySnapshot(archive.snapshot.file, file, work)
        else try {
            archive.export(entry, file, work)
        } catch (e: Failure) {
            // Malformed host metadata during authorization is recoverable.
            // Only a failed extraction invalidates this member.
            if (e.status == Status.MALFORMED) fail(Status.DAMAGED_MEMBER)
            throw e
        }
        // Apply the writer's credential fence to the actual output, including
        // bytes that were compressed in the host response.
        file.seek(0)
        val secret = origin.host.token.encodeUtf8()
        val tail = Buffer()
        val chunk = ByteArray(32768)
        while (true) {
            work.check()
            val n = file.read(chunk)
            if (n < 0) break
            tail.write(chunk, 0, n)
            if (tail.indexOf(secret) >= 0) fail(Status.IDENTITY)
            tail.skip(maxOf(0L, tail.size - secret.size + 1))
        }
    }

    override fun close() = archive.snapshot.close()
}
