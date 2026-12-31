package org.boombignose.bbnmobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ShellPolicyTest {
    private val kernel = Origin("http", "127.0.0.1", 41873)
    private val devHost = "obserp-dev.example.ts.net"

    private fun https(host: String?, port: Int = -1) = Origin("https", host, port)
    private fun http(host: String?, port: Int = -1) = Origin("http", host, port)

    @Test
    fun inboxRequiresCurrentLoopbackMainFrame() {
        assertTrue(allowsInbox(kernel, kernel, true, kernel))
        assertFalse(allowsInbox(kernel, kernel, false, kernel))
        val remote = https("org.example.ts.net")
        assertFalse(allowsInbox(remote, remote, true, remote))
        assertFalse(allowsInbox(remote, kernel, true, kernel))
        assertFalse(allowsInbox(kernel, remote, true, kernel))
        assertFalse(allowsInbox(kernel, kernel, true, kernel.copy(port = 41874)))
        assertFalse(allowsInbox(kernel, kernel, true, null))
    }

    @Test
    fun retiredPortsCannotUseNativeFeatures() {
        for (port in listOf(3447, 10000)) {
            val origin = https(devHost, port)
            assertFalse(allowsNavigation(origin, kernel))
            assertFalse(allowsDownload(origin, kernel))
            assertFalse(allowsBridgeCall(origin, kernel))
            assertFalse(allowsOAuthPopup(origin))
        }
    }

    @Test
    fun navigationStaysOnTheKernelAndTailnetHttps() {
        listOf(
            kernel,
            https("box.tail1234.ts.net"),
            https("box.tail1234.ts.net", 443),
            https("box.tail1234.ts.net", 3443),
            https(devHost, 3443),
            Origin("HTTPS", "Box.Tail1234.TS.NET", -1),
            Origin("about", null, -1),
        ).forEach { assertTrue("$it", allowsNavigation(it, kernel)) }
    }

    @Test
    fun blobAndDataCannotReplaceTheTopPage() {
        val blob = Origin("blob", null, -1)
        val data = Origin("DATA", null, -1)
        // An opaque-origin top document would sit outside the allowlist with the page's look.
        assertFalse(allowsNavigation(blob, kernel))
        assertFalse(allowsNavigation(data, kernel, mainFrame = true))
        assertTrue(allowsNavigation(blob, kernel, mainFrame = false))
        assertTrue(allowsNavigation(data, kernel, mainFrame = false))
        assertTrue(allowsNavigation(Origin("about", null, -1), kernel, mainFrame = true))
        assertFalse(allowsNavigation(https("example.com"), kernel, mainFrame = false))
    }

    @Test
    fun downloadsComeOnlyFromTheKernelOrTailnet() {
        listOf(kernel, https("box.tail1234.ts.net"))
            .forEach { assertTrue("$it", allowsDownload(it, kernel)) }
        listOf(
            Origin("blob", null, -1),
            Origin("data", null, -1),
            Origin("about", null, -1),
            http("127.0.0.1", 41874),
            https("example.com"),
            https("facebook.com"),
            Origin("file", null, -1),
        ).forEach { assertFalse("$it", allowsDownload(it, kernel)) }
        assertFalse(allowsDownload(kernel, null))
    }

    @Test
    fun offlinePageNeverShowsTheLoopbackAddress() {
        for (dark in listOf(true, false)) {
            val html = offlinePageHtml(dark)
            assertTrue(html.contains("href=\"$RETRY_URL\""))
            assertFalse(html.contains("127.0.0.1") || html.contains("localhost"))
            assertTrue(html.contains(if (dark) "#0b1222" else "#f4efe4"))
        }
    }

    @Test
    fun keyboardScriptMirrorsTheIosBridge() {
        val open = keyboardOpenScript(true)
        assertTrue(open.contains("root.dataset.kbOpen = '1';"))
        assertTrue(open.contains("root.style.setProperty('--kb-open', '1');"))
        val closed = keyboardOpenScript(false)
        assertTrue(closed.contains("delete root.dataset.kbOpen;"))
        assertTrue(closed.contains("root.style.setProperty('--kb-open', '0');"))
    }

    @Test
    fun navigationRejectsEverythingElse() {
        listOf(
            http("127.0.0.1", 41874),
            http("localhost", 41873),
            https("127.0.0.1", 41873),
            http("box.tail1234.ts.net"),
            https("box.tail1234.ts.net", 10000),
            https("box.tail1234.ts.net", 8443),
            https("ts.net"),
            https("evilts.net"),
            https("box.ts.net.evil.example"),
            https("box.tail1234.ts.net."),
            https("facebook.com"),
            https("example.com"),
            https(null),
            Origin("file", null, -1),
            Origin("content", "org.boombignose.bbnmobile.app.fileprovider", -1),
            Origin("intent", null, -1),
            Origin("javascript", null, -1),
            Origin(null, "box.tail1234.ts.net", -1),
        ).forEach { assertFalse("$it", allowsNavigation(it, kernel)) }
    }

    @Test
    fun loopbackIsTrustedOnlyAsTheRunningKernel() {
        assertFalse(allowsNavigation(kernel, null))
        // nativeBaseURL() is "" until the kernel starts, which parses to an all-null origin.
        val unstarted = Origin(null, null, -1)
        assertFalse(allowsNavigation(kernel, unstarted))
        assertFalse(allowsNavigation(Origin("file", null, -1), unstarted))
        assertTrue(allowsNavigation(https("box.tail1234.ts.net"), null))
    }

    @Test
    fun bridgeAnswersOnlyTheKernelAndTailnetMainFrame() {
        listOf(
            kernel,
            Origin("HTTP", "127.0.0.1", 41873),
            https("box.tail1234.ts.net"),
            https("box.tail1234.ts.net", 3443),
        ).forEach { assertTrue("$it", allowsBridgeCall(it, kernel)) }
    }

    @Test
    fun bridgeFailsClosedForEverythingElse() {
        listOf(
            // Navigable in the main frame, yet no trusted origin: the boot error page is about:blank.
            Origin("about", null, -1),
            Origin("about", "blank", -1),
            Origin("blob", null, -1),
            Origin("data", null, -1),
            Origin("file", null, -1),
            Origin("javascript", null, -1),
            Origin("content", "org.boombignose.bbnmobile.app.fileprovider", -1),
            Origin(null, "127.0.0.1", 41873),
            http("127.0.0.1", 41874),
            http("localhost", 41873),
            https("127.0.0.1", 41873),
            http("box.tail1234.ts.net"),
            https("box.tail1234.ts.net", 8443),
            https("box.ts.net.evil.example"),
            https("facebook.com"),
            https("example.com"),
            https(null),
        ).forEach { assertFalse("$it", allowsBridgeCall(it, kernel)) }
        // No main-frame URL yet, or the kernel not started: the loopback page is not trusted.
        assertFalse(allowsBridgeCall(null, kernel))
        assertFalse(allowsBridgeCall(kernel, null))
        assertFalse(allowsBridgeCall(kernel, Origin(null, null, -1)))
        assertFalse(allowsBridgeCall(Origin(null, null, -1), Origin(null, null, -1)))
    }

    @Test
    fun oauthPopupAllowsMetaTailnetAndLoopbackCallback() {
        listOf(
            https("facebook.com"),
            https("m.facebook.com"),
            https("fb.com"),
            https("www.fb.com"),
            https("instagram.com"),
            https("www.instagram.com"),
            Origin("HTTPS", "WWW.Facebook.COM", -1),
            https("box.tail1234.ts.net", 3443),
            http("localhost", 53682),
            http("127.0.0.1", 53682),
            http("::1", 53682),
            http("[::1]", 53682),
        ).forEach { assertTrue("$it", allowsOAuthPopup(it)) }
    }

    @Test
    fun oauthPopupRejectsLookalikesAndCleartext() {
        listOf(
            http("facebook.com"),
            https("facebook.com.evil.example"),
            https("notfacebook.com"),
            https("evilfb.com"),
            https("instagram.com.evil.example"),
            https("example.com"),
            https("evilts.net"),
            https("localhost"),
            https("box.tail1234.ts.net", 10000),
            http("box.tail1234.ts.net"),
            http("127.0.0.1.evil.example"),
            http("10.0.2.2"),
            http(null),
            Origin("intent", "facebook.com", -1),
            Origin(null, "facebook.com", -1),
        ).forEach { assertFalse("$it", allowsOAuthPopup(it)) }
    }

    @Test
    fun cameraIsOfferedOnlyWhereAJpegIsAccepted() {
        listOf(
            null,
            emptyArray<String>(),
            arrayOf(""),
            arrayOf("image/png", "image/jpeg", "image/webp"), // OCR workbench, chat attach, ops
            arrayOf("image/png,image/jpeg,image/webp"),
            arrayOf("image/*"),
            arrayOf(" IMAGE/JPEG "),
            arrayOf(".pdf", ".JPG"),
            arrayOf("*/*"),
        ).forEach { assertTrue(it?.toList().toString(), acceptsCameraJpeg(it)) }

        listOf(
            arrayOf(".zip", ".json", "application/zip", "application/json"), // Data Factory import
            arrayOf("image/png"),
            arrayOf("application/pdf"),
            arrayOf("video/*"),
        ).forEach { assertFalse(it.toList().toString(), acceptsCameraJpeg(it)) }
    }

    @Test
    fun captureFileIsAJpegNamedByTime() {
        assertEquals("capture-1764633600000.jpg", captureFileName(1764633600000))
    }

    @Test
    fun microphoneOnlyForTheKernelPageAndAudioOnly() {
        assertTrue(grantableMediaResources(kernel, kernel, arrayOf(AUDIO_CAPTURE))!!.contentEquals(arrayOf(AUDIO_CAPTURE)))
        assertTrue(grantableMediaResources(Origin("HTTP", "127.0.0.1", 41873), kernel, arrayOf(AUDIO_CAPTURE)) != null)
        listOf(
            http("127.0.0.1", 41874),
            http("localhost", 41873),
            https("127.0.0.1", 41873),
            https("box.tail1234.ts.net"),
            https(devHost, 3443),
        ).forEach { assertEquals("$it", null, grantableMediaResources(it, kernel, arrayOf(AUDIO_CAPTURE))) }
        assertEquals(null, grantableMediaResources(kernel, null, arrayOf(AUDIO_CAPTURE)))
        assertEquals(null, grantableMediaResources(kernel, kernel, emptyArray()))
        assertEquals(null, grantableMediaResources(kernel, kernel, arrayOf(AUDIO_CAPTURE, "android.webkit.resource.VIDEO_CAPTURE")))
    }

    @Test
    fun webViewEgressBypassesOnlyLoopbackTheOrgServerAndMetaOAuth() {
        assertEquals(
            listOf("localhost", "127.0.0.1", "[::1]", devHost) + META_OAUTH_HOSTS,
            webViewBypassRules(" ${devHost.uppercase()} "),
        )
        assertEquals(listOf("localhost", "127.0.0.1", "[::1]") + META_OAUTH_HOSTS, webViewBypassRules(""))
        assertEquals(webViewBypassRules(""), webViewBypassRules(null))
        // No Google host and no catch-all: Autofill, Safe Browsing and the rest stay on the dead proxy.
        webViewBypassRules(devHost).forEach {
            assertFalse(it, it.contains("google") || it.contains("gstatic") || it == "*" || it.startsWith("*.ts.net"))
        }
    }
}
