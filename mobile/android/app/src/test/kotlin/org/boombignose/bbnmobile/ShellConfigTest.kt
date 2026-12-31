package org.boombignose.bbnmobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element
import java.io.File
import java.util.Properties
import javax.xml.parsers.DocumentBuilderFactory

/**
 * Pins the shell's attack surface as it ships: the manifest read here is the merged one, with
 * every library's manifest folded in. Gradle runs unit tests from the app module dir.
 */
class ShellConfigTest {
    private val androidNs = "http://schemas.android.com/apk/res/android"
    private val appId = "org.boombignose.bbnmobile.app"

    private fun xml(path: String): Element =
        DocumentBuilderFactory.newInstance().apply { isNamespaceAware = true }
            .newDocumentBuilder().parse(File(path)).documentElement

    private fun Element.all(tag: String): List<Element> =
        getElementsByTagName(tag).let { nodes -> (0 until nodes.length).map { nodes.item(it) as Element } }

    private fun Element.android(name: String): String = getAttributeNS(androidNs, name)

    // AGP writes this file because app/build.gradle.kts sets isIncludeAndroidResources.
    private val manifest = xml(
        Properties().apply {
            ShellConfigTest::class.java.getResourceAsStream("/com/android/tools/test_config.properties")
                .use { load(it) }
        }.getProperty("android_merged_manifest")
    )
    private val application = manifest.all("application").single()

    @Test
    fun onlyExpectedShellPermissionsAreRequested() {
        // CAMERA in particular must stay out: declared but not granted, it makes Android
        // refuse ACTION_IMAGE_CAPTURE with a SecurityException. RECORD_AUDIO serves the ถาม AI
        // voice button and is asked at runtime; WebView also needs MODIFY_AUDIO_SETTINGS
        // to open any audio input. The last entry is androidx.core's own
        // signature-level permission, which no other app can hold.
        assertEquals(
            setOf(
                "android.permission.INTERNET",
                "android.permission.POST_NOTIFICATIONS",
                "android.permission.RECORD_AUDIO",
                "android.permission.MODIFY_AUDIO_SETTINGS",
                "$appId.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION",
            ),
            manifest.all("uses-permission").map { it.android("name") }.toSet()
        )
    }

    @Test
    fun mainActivityIsTheOnlyExportedComponent() {
        // Anything not explicitly exported="false" counts, so a new library component fails here.
        val exported = listOf("activity", "activity-alias", "service", "receiver", "provider")
            .flatMap { application.all(it) }
            .filter { it.android("exported") != "false" }
            .map { it.android("name") }
        assertEquals(listOf("org.boombignose.bbnmobile.MainActivity"), exported)
    }

    @Test
    fun rotationAndResizingKeepTheLiveWebView() {
        val activity = application.all("activity").single { it.android("name") == "org.boombignose.bbnmobile.MainActivity" }
        assertEquals("true", activity.android("resizeableActivity"))
        val handled = activity.android("configChanges").split('|')
        assertTrue(handled.containsAll(listOf("orientation", "screenSize", "smallestScreenSize", "screenLayout")))
    }

    @Test
    fun cleartextIsLimitedToTheLoopbackKernel() {
        assertEquals("false", application.android("usesCleartextTraffic"))
        assertEquals("@xml/network_security_config", application.android("networkSecurityConfig"))

        val config = xml("src/main/res/xml/network_security_config.xml")
        assertEquals("false", config.all("base-config").single().getAttribute("cleartextTrafficPermitted"))
        assertEquals(listOf("system"), config.all("certificates").map { it.getAttribute("src") })
        assertEquals(0, config.all("debug-overrides").size)

        val loopback = config.all("domain-config").single()
        assertEquals("true", loopback.getAttribute("cleartextTrafficPermitted"))
        val domain = loopback.all("domain").single()
        assertEquals("127.0.0.1", domain.textContent.trim())
        assertEquals("false", domain.getAttribute("includeSubdomains"))
    }

    @Test
    fun backupsStayDisabled() {
        assertEquals("false", application.android("allowBackup"))
        assertEquals("false", application.android("fullBackupContent"))
    }

    @Test
    fun captureProviderIsPrivateAndSharesOnlyTheCameraCache() {
        val provider = application.all("provider").single()
        assertEquals("androidx.core.content.FileProvider", provider.android("name"))
        assertEquals(appId + FILE_PROVIDER_SUFFIX, provider.android("authorities"))
        assertEquals("false", provider.android("exported"))
        assertEquals("true", provider.android("grantUriPermissions"))
        assertEquals("@xml/file_paths", provider.all("meta-data").single().android("resource"))

        // A path the code does not write to would make FileProvider.getUriForFile throw on device.
        val roots = xml("src/main/res/xml/file_paths.xml").all("*")
        assertEquals(listOf("cache-path"), roots.map { it.tagName })
        assertEquals("$CAPTURE_DIR/", roots.single().getAttribute("path"))
    }

    @Test
    fun everyJavascriptInterfaceMethodChecksItsCallerFirst() {
        // Injected into every frame of every page, so no method may act before the origin check.
        val source = File("src/main/kotlin/org/boombignose/bbnmobile/MainActivity.kt").readText()
        val methods = Regex("""@JavascriptInterface\s+fun\s+(\w+)\([^)]*\)[^{=]*(\{|=)\s*([^\n]*)""")
            .findAll(source).toList()
        // Every annotation must be matched, or a new method could slip past the regex.
        assertEquals(Regex("@JavascriptInterface\\b").findAll(source).count(), methods.size)
        assertTrue(methods.isNotEmpty())
        methods.forEach {
            assertTrue(it.groupValues[1], it.groupValues[3].contains("bridgeCallerTrusted()"))
        }
        assertEquals(1, Regex("addJavascriptInterface\\(").findAll(source).count())
    }
}
