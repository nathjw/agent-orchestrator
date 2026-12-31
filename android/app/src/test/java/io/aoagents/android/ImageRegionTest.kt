package io.aoagents.android

import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.RandomAccessFile

class ImageRegionTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun limitsBeforeDecode() {
        assertEquals(32, overviewSample(1024, 40000))
        ImageRegion.parse(mapOf("source" to "token", "left" to 0.0, "top" to 39000.0,
            "right" to 1024.0, "bottom" to 40000.0, "sample" to 1.0)).check(1024, 40000)
        assertThrows(IllegalArgumentException::class.java) { ImageRegion(0, 0, 65535, 65535, 1).check(65535, 65535) }
        assertEquals(2, overviewSample(2248, 2480))
        assertEquals(4, overviewSample(3600, 2400))
        assertEquals(1, overviewSample(1600, 800))
        ImageRegion(0, 0, 1600, 1600, 1).check(1600, 1600)
        ImageRegion(0, 0, 3200, 3200, 2).check(3200, 3200)
        for (region in listOf(
            ImageRegion(-1, 0, 1, 1, 1), ImageRegion(1, 0, 1, 1, 1),
            ImageRegion(0, 0, 1, 4001, 1), ImageRegion(0, 0, 1601, 1600, 1),
            ImageRegion(0, 0, 3201, 3200, 2), ImageRegion(0, 0, 1, 1, 3),
        )) assertThrows(IllegalArgumentException::class.java) { region.check(4000, 4000) }
    }

    @Test fun snapshotsAreIndependentOfTicketsUploadsAndOtherRevisions() {
        var calls = 0
        var failNext = false
        var onDecode = {}
        val outputs = mutableListOf<RandomAccessFile>()
        val previews = Previews(Documents(temp.root)) { input, output, _, _, region ->
            val marker = input.run { seek(3); read() }
            input.seek(3)
            assertThrows(java.io.IOException::class.java) { input.write(0) }
            output.write(marker)
            outputs.add(output)
            calls++
            onDecode()
            if (region != null && failNext) {
                failNext = false
                RasterResult(0)
            } else RasterResult(1, 3600, 2400)
        }
        fun open(id: String, marker: Int): Map<String, Any> = scratch(temp.root).use { file ->
            file.write(byteArrayOf(-1, -40, -1, marker.toByte()))
            val body = previews.render(file, "photo.jpg", 0, Work(id))
            val token = (body["detail"] as Map<*, *>)["source"] as String
            mapOf("source" to token, "top" to 0.0, "left" to 120.0,
                "right" to 900.0, "bottom" to 450.0, "sample" to 1.0)
        }
        try {
            val first = open("1", 23)
            val second = open("2", 42)
            assertNotEquals(first, second)
            for (bad in listOf("left" to 0.1, "right" to 3601.0, "path" to "/untrusted",
                "source" to "old", "sample" to 0.0)) {
                assertThrows(Failure::class.java) { previews.region(first + bad, Work("3")) }
            }
            assertEquals(2, calls)
            failNext = true
            assertEquals(Status.RENDER_FAILED, assertThrows(Failure::class.java) { previews.region(first, Work("3")) }.status)
            assertFalse(outputs.last().channel.isOpen)
            previews.region(first, Work("4"))
            val tile = outputs.last()
            tile.seek(0)
            assertEquals(23, tile.read())
            previews.clear("4")
            assertFalse(tile.channel.isOpen)
            onDecode = { previews.clear("1") }
            assertThrows(Failure::class.java) { previews.region(first, Work("5")) }
            assertFalse(outputs.last().channel.isOpen)
            assertThrows(Failure::class.java) { previews.region(first, Work("6")) }
            previews.region(second, Work("7"))
            outputs.last().seek(0)
            assertEquals(42, outputs.last().read())
            previews.clear()
            assertThrows(Failure::class.java) { previews.region(second, Work("8")) }
            assertTrue(outputs.none { it.channel.isOpen })
        } finally { previews.clear() }
    }
}
