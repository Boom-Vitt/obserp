package org.boombignose.bbnmobile

// Allowlist and file-chooser decisions with no android.* types, so plain JUnit can pin them.
// MainActivity still parses every URL with android.net.Uri and only hands the parts over.

internal data class Origin(val scheme: String?, val host: String?, val port: Int)

internal fun allowsInbox(source: Origin, page: Origin?, mainFrame: Boolean, kernel: Origin?): Boolean =
    mainFrame && source.host == "127.0.0.1" && source.port > 0 && source.scheme in setOf("http", "https") &&
        source == kernel && page == kernel

private fun isTailnetHttps(host: String, port: Int): Boolean {
    return host.endsWith(".ts.net") && (port == -1 || port == 443 || port == 3443)
}

/**
 * Main WebView: the embedded kernel's loopback origin, or HTTPS on a tailnet. blob:/data: only in
 * subframes: as the top document their opaque origin would sit outside the allowlist.
 */
internal fun allowsNavigation(target: Origin, kernel: Origin?, mainFrame: Boolean = true): Boolean {
    val scheme = target.scheme?.lowercase() ?: return false
    if (scheme == "about") return true
    if (scheme == "blob" || scheme == "data") return !mainFrame
    if (kernel != null && scheme == kernel.scheme && target.host == kernel.host && target.port == kernel.port) {
        return true
    }
    if (scheme != "https") return false
    val host = target.host?.lowercase() ?: return false
    return isTailnetHttps(host, target.port)
}

/** WebView's PermissionRequest.RESOURCE_AUDIO_CAPTURE, kept here so JUnit needs no android.* types. */
internal const val AUDIO_CAPTURE = "android.webkit.resource.AUDIO_CAPTURE"

/**
 * Microphone for the ถาม AI voice button: only the embedded kernel's own loopback page, and only
 * when it asks for audio alone. Tailnet pages, other origins and camera requests get nothing.
 */
internal fun grantableMediaResources(requester: Origin, kernel: Origin?, resources: Array<String>): Array<String>? {
    if (kernel == null || requester.scheme?.lowercase() != kernel.scheme?.lowercase()) return null
    if (requester.host != kernel.host || requester.port != kernel.port) return null
    if (resources.isEmpty() || resources.any { it != AUDIO_CAPTURE }) return null
    return arrayOf(AUDIO_CAPTURE)
}

/**
 * JavascriptInterface calls: only while the main frame shows the kernel or tailnet HTTPS.
 * about:/blob:/data: may be navigated to but have no trusted origin, so they get no bridge.
 */
internal fun allowsBridgeCall(mainFrame: Origin?, kernel: Origin?): Boolean {
    val scheme = mainFrame?.scheme?.lowercase() ?: return false
    if (scheme != "http" && scheme != "https") return false
    return allowsNavigation(mainFrame, kernel)
}

/** DownloadListener: what a trusted main frame could show. blob:/data: cannot leave the WebView. */
internal fun allowsDownload(target: Origin, kernel: Origin?): Boolean = allowsBridgeCall(target, kernel)

/** The offline page's retry link; MainActivity intercepts it, so it never reaches the network. */
internal const val RETRY_URL = "obserp-shell://retry"

/** Shown instead of WebView's own error page, which names the kernel's 127.0.0.1:<port>. */
internal fun offlinePageHtml(dark: Boolean): String {
    val bg = if (dark) "#0b1222" else "#f4efe4"
    val fg = if (dark) "#f4efe4" else "#0b1222"
    return """
        <!doctype html>
        <html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head>
        <body style="font-family:sans-serif;background:$bg;color:$fg;padding:28px;text-align:center;">
          <h2>obserp is not reachable</h2>
          <p>ไม่สามารถเชื่อมต่อ obserp ได้ในขณะนี้</p>
          <p><a href="$RETRY_URL" style="color:$fg;font-weight:bold;">Try again · ลองอีกครั้ง</a></p>
        </body></html>
    """.trimIndent()
}

/** Same document state the iOS shell sets, so the SPA's keyboard CSS works on both. */
internal fun keyboardOpenScript(open: Boolean): String = """
    (function(){
      const root = document.documentElement;
      if (!root) return;
      ${if (open) "root.dataset.kbOpen = '1';" else "delete root.dataset.kbOpen;"}
      root.style.setProperty('--kb-open', '${if (open) "1" else "0"}');
    })();
"""

/** OAuth popup: Meta sign-in hosts and the tailnet over HTTPS, plus the loopback callback. */
internal fun allowsOAuthPopup(target: Origin): Boolean {
    val scheme = target.scheme?.lowercase() ?: return false
    val host = target.host?.lowercase() ?: return false
    if (scheme == "https") {
        if (host == "facebook.com" || host.endsWith(".facebook.com") ||
            host == "fb.com" || host.endsWith(".fb.com") ||
            host == "instagram.com" || host.endsWith(".instagram.com")
        ) {
            return true
        }
        return isTailnetHttps(host, target.port)
    }
    if (scheme == "http") {
        return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
    }
    return false
}

/**
 * Every WebView request outside these hosts goes to a dead proxy (MainActivity.lockWebViewEgress),
 * including WebView's own Google calls such as Autofill's content-autofill.googleapis.com.
 * - loopback: the embedded kernel serves every page and proxies the org server itself.
 * - the linked org server: the Meta OAuth redirect lands on its tailnet callback.
 * - Meta OAuth (the CRM inbox's Facebook/Instagram connect popup, allowsOAuthPopup): the dialog on
 *   facebook.com / instagram.com loads its scripts and images from fbcdn.net / cdninstagram.com.
 */
internal val META_OAUTH_HOSTS = listOf(
    "facebook.com", "*.facebook.com", "*.fbcdn.net", "fb.com", "*.fb.com",
    "instagram.com", "*.instagram.com", "*.cdninstagram.com",
)

internal fun webViewBypassRules(orgHost: String?): List<String> =
    listOf("localhost", "127.0.0.1", "[::1]") +
        listOfNotNull(orgHost?.trim()?.lowercase()?.takeIf { it.isNotEmpty() }) +
        META_OAUTH_HOSTS

/** Camera captures live here under cacheDir; res/xml/file_paths.xml shares exactly this folder. */
internal const val CAPTURE_DIR = "camera"

/** AndroidManifest.xml declares the FileProvider as `${applicationId}` + this suffix. */
internal const val FILE_PROVIDER_SUFFIX = ".fileprovider"

internal fun captureFileName(nowMillis: Long) = "capture-$nowMillis.jpg"

private val JPEG_ACCEPT = setOf("*/*", "image/*", "image/jpeg", "image/jpg", ".jpg", ".jpeg")

/** The camera writes JPEG, so it is offered only when the page's file input would accept one. */
internal fun acceptsCameraJpeg(acceptTypes: Array<String>?): Boolean {
    val types = acceptTypes.orEmpty()
        .flatMap { it.split(",") }
        .map { it.trim().lowercase() }
        .filter { it.isNotEmpty() }
    return types.isEmpty() || types.any { it in JPEG_ACCEPT }
}
