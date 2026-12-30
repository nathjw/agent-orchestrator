package io.aoagents.android

import java.io.File
import org.junit.Assert.*
import org.junit.Test

class ReleaseIdentityTest {
    @Test fun releaseUsesTheBundledEntryAndItsOwnPackage() {
        assertFalse(BuildConfig.DEBUG)
        assertEquals("release", BuildConfig.BUILD_TYPE)
        assertTrue(BuildConfig.APPLICATION_ID in setOf("io.aoagents.android", "io.aoagents.android.candidate"))
        assertTrue(BuildConfig.VERSION_CODE > 0)
        val assets = File("build/generated/mobileAssets")
        val html = assets.resolve(assetPath(ENTRY, true, "GET")!!).readText()
        assertTrue(html.contains("""<meta name="ao-version" content="${BuildConfig.VERSION_NAME}">"""))
        assertTrue(Regex("""<meta name="ao-commit" content="[a-f0-9]{40}">""").containsMatchIn(html))
        val references = Regex("""(?:src|href)="(/[^"]+)"""").findAll(html).map { it.groupValues[1] }.toList()
        assertEquals(setOf("js", "css", "svg"), references.map { it.substringAfterLast('.') }.toSet())
        val logo = references.single { it.endsWith(".svg") }
        assertTrue(html.contains("""<link rel="preload" as="image" href="$logo""""))
        for (path in references) {
            val local = assetPath(ORIGIN + path, false, "GET")!!
            assertTrue(assets.resolve(local).length() > 0)
            if (local.endsWith(".js")) assertFalse(assets.resolve(local).readText().contains("fixture-report"))
        }
    }
}
