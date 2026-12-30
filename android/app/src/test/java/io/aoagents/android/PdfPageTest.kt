package io.aoagents.android

import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.IOException
import java.io.RandomAccessFile

class PdfPageTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun retainsOnlyReadOnlyVerifiedSourceAcrossPages() {
        val inputs = mutableListOf<RandomAccessFile>()
        val outputs = mutableListOf<RandomAccessFile>()
        val pages = mutableListOf<Int>()
        val reader = Previews(Documents(temp.root)) { input, output, page, pdf, region ->
            assertTrue(pdf)
            assertNull(region)
            assertEquals('%'.code, input.read())
            assertThrows(IOException::class.java) { input.write(1) }
            inputs.add(input)
            outputs.add(output)
            output.write(1)
            pages.add(page)
            RasterResult(if (page == 1) 0 else 38)
        }
        val body = scratch(temp.root).use {
            it.write("%PDF-1.7".toByteArray())
            it.setLength(FILE_LIMIT - 1L)
            reader.render(it, "survey.pdf", 3, Work("open"))
        }
        assertTrue(temp.root.listFiles()!!.isEmpty())
        val args = mapOf("document" to body.getValue("document"), "page" to 5.0)
        for (bad in listOf("page" to 39.0, "page" to 0.0, "page" to 2.5, "path" to "file", "document" to "old")) {
            assertThrows(Failure::class.java) { reader.page(args + bad, Work()) }
        }
        assertThrows(Failure::class.java) { reader.page(args, Work().apply { cancel() }) }
        assertThrows(Failure::class.java) { reader.page(args + ("page" to 2.0), Work("fail")) }
        assertFalse(outputs.last().channel.isOpen)
        reader.page(args, Work("next"))
        reader.clear("next")
        assertFalse(outputs.last().channel.isOpen)
        reader.page(args + ("page" to 4.0), Work("previous"))
        assertEquals(listOf(3, 1, 4, 3), pages)
        assertTrue(inputs.all { it === inputs.first() && it.channel.isOpen })
        reader.clear("open")
        assertFalse(inputs.first().channel.isOpen)
        assertTrue(outputs.none { it.channel.isOpen })
        assertThrows(Failure::class.java) { reader.page(args, Work()) }
    }
}
