package org.boombignose.bbnmobile

import android.Manifest
import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Activity
import android.app.AlertDialog
import android.app.Dialog
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Message
import android.provider.MediaStore
import android.provider.Settings
import android.system.Os
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.window.OnBackInvokedDispatcher
import androidx.core.content.FileProvider
import androidx.webkit.ProxyConfig
import androidx.webkit.ProxyController
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewFeature
import androidx.webkit.WebViewCompat
import androidx.webkit.ScriptHandler
import java.util.UUID
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.min

/**
 * Thin native Android WebView shell hosting the embedded Go `obserpd` v2.1.0
 * Cream Ledger SPA on Android Phone & Android Tablet (counterpart to Wails Desktop).
 */
class MainActivity : Activity() {
    companion object {
        private const val DEV_SERVER_ORIGIN = "https://obserp-dev.example.ts.net:3443"
        // Port 0 never has a listener, so a proxied request fails at once on the phone itself.
        private const val DEAD_PROXY = "http://127.0.0.1:0"
        private const val PREFS_NAME = "obserp_prefs"
        private const val KEY_THEME = "theme_preference"
        private const val REQUEST_FILE_CHOOSER = 4101
        private const val REQUEST_INBOX = 4103
        private const val INBOX = "obserp.inbox"
        private const val REQUEST_RECORD_AUDIO = 4102
        private const val COLOR_LIGHT_STAGE = 0xFFF4EFE4.toInt()
        private const val COLOR_DARK_STAGE = 0xFF0B1222.toInt()
        private const val COLOR_LIGHT_INK = 0xFF0B1222.toInt()
        private const val COLOR_DARK_INK = 0xFFF4EFE4.toInt()
        private const val COLOR_LIGHT_BORDER = 0xFFDDD4C3.toInt()
        private const val COLOR_DARK_BORDER = 0xFF23314F.toInt()
        private const val ZOOM_LOCK_JS = """
            (function(){
              var content='width=device-width, initial-scale=1.0, maximum-scale=1.0, minimum-scale=1.0, user-scalable=no, viewport-fit=cover, interactive-widget=resizes-content';
              var m=document.querySelector('meta[name="viewport"]');
              if(!m && document.head){m=document.createElement('meta');m.name='viewport';document.head.appendChild(m);}
              if(m && m.content!==content){m.content=content;}
              if(!window.__obserpZoomLocked){
                window.__obserpZoomLocked=true;
                document.addEventListener('touchmove',function(e){if(e.touches && e.touches.length>1){e.preventDefault();}},{passive:false});
              }
            })();
        """
        private const val NATIVE_BACK_JS =
            "(function(){var e=new CustomEvent('obserp:native-back',{cancelable:true});" +
                "window.dispatchEvent(e);return e.defaultPrevented;})()"
    }

    private lateinit var rootContainer: FrameLayout
    private lateinit var webView: WebView
    private lateinit var splashOverlay: LinearLayout
    private var splashSpinner: ProgressBar? = null
    private var oauthDialog: Dialog? = null
    private var oauthWebView: WebView? = null
    private var fileChooserCallback: ValueCallback<Array<Uri>>? = null
    private var pendingCapture: File? = null
    private var pendingMicRequest: PermissionRequest? = null
    @Volatile private var lockedOrgHost: String? = null
    private var kernelBooting = false
    private var showingErrorPage = false
    private var imeOpen = false

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        resetInbox()
        val initialDark = isDarkModeActive()
        val stageColor = if (initialDark) COLOR_DARK_STAGE else COLOR_LIGHT_STAGE
        val inkColor = if (initialDark) COLOR_DARK_INK else COLOR_LIGHT_INK
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            @Suppress("DEPRECATION")
            window.setDecorFitsSystemWindows(false)
        }

        if ((applicationInfo.flags and ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
            WebView.setWebContentsDebuggingEnabled(true)
        }
        // A capture is only needed while its page is alive; drop any left by an earlier run.
        File(cacheDir, CAPTURE_DIR).deleteRecursively()

        // Before the first WebView exists; bootLocalKernel adds the org host and waits for it.
        lockWebViewEgress(null) {}
        webView = WebView(this).apply {
            setBackgroundColor(stageColor)
            overScrollMode = View.OVER_SCROLL_NEVER
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.mediaPlaybackRequiresUserGesture = false
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            settings.setSupportZoom(false)
            settings.builtInZoomControls = false
            settings.displayZoomControls = false
            settings.useWideViewPort = true
            settings.loadWithOverviewMode = true
            settings.setSupportMultipleWindows(true)
            settings.javaScriptCanOpenWindowsAutomatically = true
            addJavascriptInterface(NativeHostInterface(), "obserpNativeAndroid")
            setDownloadListener { url, userAgent, contentDisposition, mimeType, _ ->
                startDownload(url, userAgent, contentDisposition, mimeType)
            }
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    if (request.url.toString() == RETRY_URL) {
                        bootLocalKernel()
                        return true
                    }
                    return !allowsNavigation(request.url.origin(), kernelOrigin(), request.isForMainFrame)
                }

                // ERROR_UNKNOWN is also a load cut short on purpose (a download, a cancelled navigation).
                override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                    if (request.isForMainFrame && error.errorCode != ERROR_UNKNOWN && error.errorCode != ERROR_UNSUPPORTED_SCHEME) {
                        showErrorPage(offlinePageHtml(isDarkModeActive()))
                    }
                }

                override fun onPageStarted(view: WebView, url: String?, favicon: android.graphics.Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    resetInbox()
                    if (url?.startsWith("http") == true) showingErrorPage = false
                }

                override fun onPageFinished(view: WebView, url: String?) {
                    super.onPageFinished(view, url)
                    view.evaluateJavascript(ZOOM_LOCK_JS, null)
                    dismissSplashOverlay()
                }

                // Unhandled, a renderer crash or low-memory kill takes the whole app down with it.
                // A fresh activity gets a fresh WebView; the kernel and its session cookie stay up.
                override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                    recreate()
                    return true
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onCreateWindow(
                    view: WebView?,
                    isDialog: Boolean,
                    isUserGesture: Boolean,
                    resultMsg: Message?
                ): Boolean {
                    val transport = resultMsg?.obj as? WebView.WebViewTransport ?: return false
                    showOAuthPopup(transport, resultMsg)
                    return true
                }

                // getUserMedia for the ถาม AI voice button. Only the kernel's loopback page may have
                // the microphone; the OS permission is asked the first time the page wants it.
                override fun onPermissionRequest(request: PermissionRequest) {
                    val kernel = if (ObserpBridge.isAvailable) Uri.parse(ObserpBridge.nativeBaseURL()).origin() else null
                    val grant = grantableMediaResources(request.origin.origin(), kernel, request.resources)
                    when {
                        grant == null -> request.deny()
                        checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED ->
                            request.grant(grant)
                        else -> {
                            pendingMicRequest?.deny()
                            pendingMicRequest = request
                            requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQUEST_RECORD_AUDIO)
                        }
                    }
                }

                override fun onPermissionRequestCanceled(request: PermissionRequest) {
                    if (pendingMicRequest === request) pendingMicRequest = null
                }

                // Without this an <input type="file"> does nothing in a WebView, so OCR
                // upload, chat image attach and Data Factory import were dead on Android.
                // Image inputs also get the camera, so an invoice can be photographed on the spot.
                override fun onShowFileChooser(
                    view: WebView?,
                    callback: ValueCallback<Array<Uri>>,
                    params: FileChooserParams
                ): Boolean {
                    fileChooserCallback?.onReceiveValue(null)
                    fileChooserCallback = callback
                    pendingCapture = null
                    val picker = params.createIntent()
                    if (params.mode == FileChooserParams.MODE_OPEN_MULTIPLE) {
                        picker.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                    }
                    val camera = cameraCaptureIntent(params)
                    val intent = when {
                        camera == null -> picker
                        params.isCaptureEnabled -> camera
                        else -> Intent.createChooser(picker, null)
                            .putExtra(Intent.EXTRA_INITIAL_INTENTS, arrayOf(camera))
                    }
                    if (!startFileChooser(intent)) {
                        // No usable camera app after all: the plain picker beats a dead input.
                        pendingCapture = null
                        if (intent === picker || !startFileChooser(picker)) {
                            fileChooserCallback = null
                            callback.onReceiveValue(null)
                        }
                    }
                    return true
                }
            }
        }

        val density = resources.displayMetrics.density
        val logoSizePx = (80 * density).toInt()
        val gapPx = (18 * density).toInt()
        val spinner = ProgressBar(this@MainActivity).apply {
            isIndeterminate = true
            indeterminateTintList = ColorStateList.valueOf(inkColor)
        }
        splashSpinner = spinner
        splashOverlay = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setBackgroundColor(stageColor)
            addView(
                ImageView(this@MainActivity).apply {
                    setImageResource(R.mipmap.ic_launcher)
                    scaleType = ImageView.ScaleType.FIT_CENTER
                },
                LinearLayout.LayoutParams(logoSizePx, logoSizePx)
            )
            addView(
                spinner,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply {
                    topMargin = gapPx
                }
            )
        }

        rootContainer = FrameLayout(this).apply {
            setBackgroundColor(stageColor)
            addView(
                webView,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT
                )
            )
            addView(
                splashOverlay,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT
                )
            )
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            rootContainer.setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(
                    WindowInsets.Type.systemBars() or
                        WindowInsets.Type.displayCutout() or
                        WindowInsets.Type.ime()
                )
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
                val open = insets.isVisible(WindowInsets.Type.ime())
                if (open != imeOpen) {
                    imeOpen = open
                    webView.evaluateJavascript(keyboardOpenScript(open), null)
                }
                WindowInsets.CONSUMED
            }
        }

        setContentView(rootContainer)
        applyNativeTheme(initialDark)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            rootContainer.requestApplyInsets()
        }
        // The stage colour under the bars is rootContainer's; API 35+ draws them transparent already.
        if (Build.VERSION.SDK_INT in Build.VERSION_CODES.R..Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            @Suppress("DEPRECATION")
            window.statusBarColor = Color.TRANSPARENT
            @Suppress("DEPRECATION")
            window.navigationBarColor = Color.TRANSPARENT
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) window.isNavigationBarContrastEnforced = false
        // Only used once the manifest opts in (enableOnBackInvokedCallback); onBackPressed covers the rest.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            onBackInvokedDispatcher.registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT) {
                handleBack()
            }
        }

        bootLocalKernel()
    }

    private fun currentThemePreference(): String {
        val raw = getSharedPreferences(PREFS_NAME, MODE_PRIVATE).getString(KEY_THEME, "system")
        return when (raw?.trim()?.lowercase()) {
            "light", "dark" -> raw.trim().lowercase()
            else -> "system"
        }
    }

    private fun isSystemDark(config: Configuration = resources.configuration): Boolean {
        return (config.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
    }

    private fun isDarkModeActive(): Boolean {
        // Dark (Lantern Ledger) unless the user picked light, matching the SPA's native default.
        return currentThemePreference() != "light"
    }

    private fun applyNativeTheme(dark: Boolean) {
        val stageColor = if (dark) COLOR_DARK_STAGE else COLOR_LIGHT_STAGE
        val inkColor = if (dark) COLOR_DARK_INK else COLOR_LIGHT_INK
        if (this::rootContainer.isInitialized) rootContainer.setBackgroundColor(stageColor)
        if (this::webView.isInitialized) webView.setBackgroundColor(stageColor)
        if (this::splashOverlay.isInitialized) splashOverlay.setBackgroundColor(stageColor)
        splashSpinner?.indeterminateTintList = ColorStateList.valueOf(inkColor)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val lightMask = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
                WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS
            window.insetsController?.setSystemBarsAppearance(if (dark) 0 else lightMask, lightMask)
        } else {
            @Suppress("DEPRECATION")
            window.statusBarColor = stageColor
            @Suppress("DEPRECATION")
            window.navigationBarColor = stageColor
            @Suppress("DEPRECATION")
            val lightFlags = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
            @Suppress("DEPRECATION")
            window.decorView.systemUiVisibility = if (dark) {
                window.decorView.systemUiVisibility and lightFlags.inv()
            } else {
                window.decorView.systemUiVisibility or lightFlags
            }
        }
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyNativeTheme(isDarkModeActive())
        if (this::webView.isInitialized) {
            val sysDark = isSystemDark(newConfig)
            webView.evaluateJavascript(
                "window.dispatchEvent(new CustomEvent('obserp:system-theme',{detail:{dark:$sysDark}}));",
                null
            )
        }
    }

    private fun dismissSplashOverlay() {
        if (!this::splashOverlay.isInitialized || splashOverlay.visibility == View.GONE) return
        splashOverlay.visibility = View.GONE
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun showOAuthPopup(transport: WebView.WebViewTransport, resultMsg: Message) {
        // A re-link moves the org host the Meta OAuth callback has to reach.
        val org = if (ObserpBridge.isAvailable) Uri.parse(ObserpBridge.nativeServerOrigin()).host else null
        if (org != lockedOrgHost) lockWebViewEgress(org) {}
        dismissOAuthPopup()
        val dark = isDarkModeActive()
        val cream = if (dark) COLOR_DARK_STAGE else COLOR_LIGHT_STAGE
        val ink = if (dark) COLOR_DARK_INK else COLOR_LIGHT_INK
        val border = if (dark) COLOR_DARK_BORDER else COLOR_LIGHT_BORDER
        val density = resources.displayMetrics.density

        val popupWV = WebView(this).apply {
            setBackgroundColor(cream)
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            settings.setSupportMultipleWindows(false)
            CookieManager.getInstance().setAcceptThirdPartyCookies(this, true)
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    val url = request.url
                    if (url.toString() == "about:blank") return false
                    if (!allowsOAuthPopupUri(url)) {
                        dismissOAuthPopup()
                        return true
                    }
                    return false
                }

                override fun onPageStarted(view: WebView, url: String?, favicon: android.graphics.Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    if (!url.isNullOrEmpty() && url != "about:blank" && !allowsOAuthPopupUri(Uri.parse(url))) {
                        view.stopLoading()
                        dismissOAuthPopup()
                    }
                }

                // Every WebView on a dead renderer must handle it, or Android kills the app.
                override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                    dismissOAuthPopup()
                    return true
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onCloseWindow(window: WebView?) {
                    dismissOAuthPopup()
                }
            }
        }

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setBackgroundColor(cream)
            val padH = (14 * density).toInt()
            val padV = (10 * density).toInt()
            setPadding(padH, padV, padH, padV)
            addView(
                TextView(this@MainActivity).apply {
                    text = "Facebook Login — obserp"
                    setTextColor(ink)
                    textSize = 15f
                    typeface = Typeface.DEFAULT_BOLD
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
            )
            addView(
                TextView(this@MainActivity).apply {
                    text = "✕"
                    setTextColor(ink)
                    textSize = 16f
                    gravity = Gravity.CENTER
                    val btnPad = (6 * density).toInt()
                    setPadding(btnPad * 2, btnPad, btnPad * 2, btnPad)
                    setOnClickListener { dismissOAuthPopup() }
                },
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            )
        }

        val divider = View(this).apply {
            setBackgroundColor(border)
        }

        val dialogRoot = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(cream)
            addView(header, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))
            addView(divider, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, (1 * density).toInt().coerceAtLeast(1)))
            addView(popupWV, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f))
        }

        val dialog = Dialog(this).apply {
            requestWindowFeature(Window.FEATURE_NO_TITLE)
            setContentView(dialogRoot)
            setCancelable(true)
            setOnDismissListener {
                if (oauthWebView === popupWV) {
                    oauthWebView = null
                }
                if (oauthDialog === this) {
                    oauthDialog = null
                }
                popupWV.stopLoading()
                popupWV.detachAndDestroy()
            }
        }

        oauthDialog = dialog
        oauthWebView = popupWV
        dialog.show()

        val dm = resources.displayMetrics
        val width = min((dm.widthPixels * 0.92f).toInt(), (540 * density).toInt())
        val height = min((dm.heightPixels * 0.84f).toInt(), (700 * density).toInt())
        dialog.window?.setLayout(width, height)
        @Suppress("DEPRECATION")
        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)

        transport.webView = popupWV
        resultMsg.sendToTarget()
    }

    private fun dismissOAuthPopup() {
        val dlg = oauthDialog
        oauthDialog = null
        val pwv = oauthWebView
        oauthWebView = null
        if (dlg != null && dlg.isShowing) {
            dlg.dismiss()
        } else {
            pwv?.stopLoading()
            pwv?.detachAndDestroy()
        }
    }

    private fun WebView.detachAndDestroy() {
        (parent as? ViewGroup)?.removeView(this)
        destroy()
    }

    /**
     * Fail closed: WebView requests outside webViewBypassRules go to DEAD_PROXY. False when this
     * WebView cannot take a proxy override, and then nothing may load.
     */
    private fun lockWebViewEgress(orgHost: String?, applied: Runnable): Boolean {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE)) return false
        val config = ProxyConfig.Builder()
            .addProxyRule(DEAD_PROXY)
            .removeImplicitRules()
            .apply { webViewBypassRules(orgHost).forEach { addBypassRule(it) } }
            .build()
        ProxyController.getInstance().setProxyOverride(config, Executor(Runnable::run), applied)
        lockedOrgHost = orgHost
        return true
    }

    private fun bootLocalKernel() {
        if (kernelBooting) return
        kernelBooting = true
        Thread {
            if ((applicationInfo.flags and ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
                val existing = Os.getenv("OBSERP_TAILSCALE_SERVER_ORIGIN")
                if (existing.isNullOrBlank()) {
                    Os.setenv("OBSERP_TAILSCALE_SERVER_ORIGIN", DEV_SERVER_ORIGIN, false)
                }
                if (intent?.getBooleanExtra("obserp_local_only", false) == true) {
                    Os.setenv("OBSERP_MOBILE_LOCAL_ONLY", "1", true)
                }
                if (intent?.getBooleanExtra("obserp_seed_fixture", false) == true) {
                    Os.setenv("OBSERP_MOBILE_SEED_FIXTURE", "1", true)
                }
                intent?.getStringExtra("obserp_fixture_password")?.let {
                    Os.setenv("OBSERP_MOBILE_FIXTURE_PASSWORD", it, true)
                }
            }
            val result = ObserpBridge.startEntryURL(filesDir).mapCatching { entryUrl ->
                val applied = CountDownLatch(1)
                val locked = lockWebViewEgress(Uri.parse(ObserpBridge.nativeServerOrigin()).host) { applied.countDown() }
                check(locked && applied.await(10, TimeUnit.SECONDS)) {
                    "This Android System WebView cannot limit its network access, so obserp will not open. " +
                        "Update Android System WebView and reopen the app."
                }
                entryUrl
            }
            runOnUiThread {
                kernelBooting = false
                if (isDestroyed || isFinishing) return@runOnUiThread
                result
                    .onSuccess { entryUrl ->
                        showingErrorPage = false
                        installInbox()
                        webView.loadUrl(entryUrl)
                    }
                    .onFailure { err ->
                        val msg = err.message.orEmpty()
                            .replace("&", "&amp;")
                            .replace("<", "&lt;")
                            .replace(">", "&gt;")
                        val bg = if (isDarkModeActive()) "#0b1222" else "#f4efe4"
                        val fg = if (isDarkModeActive()) "#f4efe4" else "#0b1222"
                        showErrorPage(
                            """
                            <!doctype html>
                            <html><body style="font-family:sans-serif;background:$bg;color:$fg;padding:28px;">
                              <h2>obserp v2.1.0 Kernel</h2>
                              <p>$msg</p>
                              <p><a href="$RETRY_URL" style="color:$fg;font-weight:bold;">Try again · ลองอีกครั้ง</a></p>
                            </body></html>
                            """.trimIndent()
                        )
                    }
            }
        }.start()
    }

    private fun showErrorPage(html: String) {
        showingErrorPage = true
        dismissSplashOverlay()
        webView.loadDataWithBaseURL(null, html, "text/html", "utf-8", null)
    }

    /** Back to the foreground: an error page retries, and a kernel page whose listener died reboots. */
    private fun recoverKernelIfUnreachable() {
        if (!this::webView.isInitialized || kernelBooting) return
        if (showingErrorPage) {
            bootLocalKernel()
            return
        }
        val kernel = kernelOrigin() ?: return
        val shown = webView.url?.let { Uri.parse(it).origin() } ?: return
        if (shown.scheme != kernel.scheme || shown.host != kernel.host || shown.port != kernel.port) return
        val base = ObserpBridge.nativeBaseURL()
        Thread {
            // Any HTTP answer means the listener is up; only a refused or timed-out connection counts.
            val alive = try {
                (URL(base).openConnection() as HttpURLConnection).run {
                    connectTimeout = 2000
                    readTimeout = 2000
                    try { responseCode > 0 } finally { disconnect() }
                }
            } catch (_: IOException) {
                false
            }
            if (!alive) runOnUiThread { if (!isDestroyed && !isFinishing) bootLocalKernel() }
        }.start()
    }

    /**
     * Files go to Downloads through the system DownloadManager with the page's own cookie. A loopback URL
     * never goes to another app: no browser could open it, and it would show the kernel's port.
     */
    private fun startDownload(url: String, userAgent: String?, contentDisposition: String?, mimeType: String?) {
        val uri = Uri.parse(url)
        val kernel = kernelOrigin()
        if (!allowsDownload(uri.origin(), kernel)) return
        val name = URLUtil.guessFileName(url, contentDisposition, mimeType)
        val request = DownloadManager.Request(uri)
            .setTitle(name)
            .setDescription("obserp")
            .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
        mimeType?.takeIf { it.isNotBlank() }?.let { request.setMimeType(it) }
        userAgent?.let { request.addRequestHeader("User-Agent", it) }
        CookieManager.getInstance().getCookie(url)?.let { request.addRequestHeader("Cookie", it) }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            request.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name)
        } else {
            // API 28 needs a storage permission for public Downloads; the app's own folder does not.
            request.setDestinationInExternalFilesDir(this, Environment.DIRECTORY_DOWNLOADS, name)
        }
        try {
            checkNotNull(getSystemService(DownloadManager::class.java)).enqueue(request)
        } catch (_: RuntimeException) {
            // The Download Manager app is disabled. Tailnet HTTPS can still open in a browser.
            if (uri.origin() == kernel) return
            try {
                startActivity(Intent(Intent.ACTION_VIEW, uri))
            } catch (_: ActivityNotFoundException) {
            }
        }
    }

    /** The SPA may take Back (close a sheet, leave a sub-page) by preventing 'obserp:native-back'. */
    private fun handleBack() {
        if (!this::webView.isInitialized) {
            finish()
            return
        }
        webView.evaluateJavascript(NATIVE_BACK_JS) { handled ->
            if (handled == "true" || isDestroyed || isFinishing) return@evaluateJavascript
            if (webView.canGoBack()) webView.goBack() else finish()
        }
    }

    private fun Uri.origin() = Origin(scheme, host, port)

    private fun kernelOrigin(): Origin? =
        if (ObserpBridge.isAvailable) Uri.parse(ObserpBridge.nativeBaseURL()).origin() else null

    // A JavascriptInterface is injected into every frame and says nothing about its caller, so each
    // call re-checks the main frame's committed URL. Bridge calls arrive on the JavaBridge thread and
    // WebView may only be read on the UI thread; a UI thread that does not answer in time fails closed.
    // shortcut: a subframe of a trusted page still passes; the kernel CSP (default-src 'self') keeps
    // frames same-origin. Move privileged actions to WebViewCompat.addWebMessageListener (isMainFrame).
    private fun bridgeCallerTrusted(): Boolean {
        val url = AtomicReference<String?>()
        val done = CountDownLatch(1)
        runOnUiThread {
            try {
                if (!isDestroyed && !isFinishing && this::webView.isInitialized) url.set(webView.url)
            } finally {
                done.countDown()
            }
        }
        if (!done.await(2, TimeUnit.SECONDS)) return false
        val current = url.get() ?: return false
        return allowsBridgeCall(Uri.parse(current).origin(), kernelOrigin())
    }

    private fun allowsOAuthPopupUri(uri: Uri): Boolean = allowsOAuthPopup(uri.origin())

    private fun captureUri(file: File): Uri =
        FileProvider.getUriForFile(this, packageName + FILE_PROVIDER_SUFFIX, file)

    // The camera app writes the photo through a one-shot grant on a content:// URI into our
    // private cache, so the shell needs neither the CAMERA nor any storage permission.
    // shortcut: the photo is lost if Android kills the app while the camera is open (the page
    // reloads without its file input); persist and re-offer it if demo devices run that low.
    private fun cameraCaptureIntent(params: WebChromeClient.FileChooserParams): Intent? {
        val opensFiles = params.mode == WebChromeClient.FileChooserParams.MODE_OPEN ||
            params.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE
        if (!opensFiles || !acceptsCameraJpeg(params.acceptTypes)) return null
        if (!packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) return null
        val dir = File(cacheDir, CAPTURE_DIR)
        if (!dir.mkdirs() && !dir.isDirectory) return null
        val file = File(dir, captureFileName(System.currentTimeMillis()))
        val uri = captureUri(file)
        pendingCapture = file
        return Intent(MediaStore.ACTION_IMAGE_CAPTURE)
            .putExtra(MediaStore.EXTRA_OUTPUT, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
            .apply { clipData = ClipData.newRawUri(null, uri) }
    }

    private fun startFileChooser(intent: Intent): Boolean = try {
        @Suppress("DEPRECATION")
        startActivityForResult(intent, REQUEST_FILE_CHOOSER)
        true
    } catch (_: ActivityNotFoundException) {
        false
    } catch (_: SecurityException) {
        false
    }

    @Deprecated("Deprecated in Java")
    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<String>, grantResults: IntArray) {
        if (requestCode == REQUEST_INBOX) {
            val scope = pendingInbox
            pendingInbox = null
            if (scope != null) consentInbox(scope)
            return
        }
        if (requestCode == REQUEST_RECORD_AUDIO) {
            val request = pendingMicRequest
            pendingMicRequest = null
            if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED) {
                request?.grant(arrayOf(AUDIO_CAPTURE))
            } else {
                request?.deny()
                // No rationale right after a denial: Android will not ask again, only Settings can.
                if (!shouldShowRequestPermissionRationale(Manifest.permission.RECORD_AUDIO)) showMicSettingsPrompt()
            }
            return
        }
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode == REQUEST_FILE_CHOOSER) {
            // Always answer: an unanswered callback blocks every later file input.
            val capture = pendingCapture
            pendingCapture = null
            // Camera apps answer RESULT_OK without a data URI; the written file is the result.
            val photo = capture?.takeIf { resultCode == RESULT_OK && it.length() > 0 }
            if (photo == null) capture?.delete()
            // parseResult reads only data.data, the first of several picked files.
            val picked = data?.clipData?.takeIf { resultCode == RESULT_OK }
                ?.let { clip -> (0 until clip.itemCount).mapNotNull { clip.getItemAt(it).uri } }
                ?.takeIf { it.isNotEmpty() }
                ?.toTypedArray()
            fileChooserCallback?.onReceiveValue(
                when {
                    photo != null -> arrayOf(captureUri(photo))
                    picked != null -> picked
                    else -> WebChromeClient.FileChooserParams.parseResult(resultCode, data)
                }
            )
            fileChooserCallback = null
            return
        }
        @Suppress("DEPRECATION")
        super.onActivityResult(requestCode, resultCode, data)
    }

    private fun showMicSettingsPrompt() {
        if (isDestroyed || isFinishing) return
        AlertDialog.Builder(this)
            .setTitle("Microphone is off · ไมโครโฟนถูกปิด")
            .setMessage("Allow the microphone for obserp in App Settings to ask questions by voice.")
            .setNegativeButton("Not now", null)
            .setPositiveButton("Open Settings") { _, _ ->
                try {
                    startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
                } catch (_: ActivityNotFoundException) {
                }
            }
            .show()
    }

    private val notices by lazy { getSystemService(NotificationManager::class.java)!! }
    private var inboxScript: ScriptHandler? = null
    private var pendingInbox: String? = null
    private var inboxScope: String? = null
    private var inboxToken: String? = null
    private var inboxEnabled = false

    private fun resetInbox() {
        inboxScope = null
        inboxToken = null
        inboxEnabled = false
        notices.cancel(REQUEST_INBOX)
    }

    private fun inboxPage() = webView.url?.let { Uri.parse(it).origin() }

    private fun currentInboxPage(): Boolean {
        val page = inboxPage() ?: return false
        return allowsInbox(page, page, true, kernelOrigin())
    }

    private fun installInbox() {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER) ||
            !WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) return
        val kernel = kernelOrigin() ?: return
        if (!allowsInbox(kernel, kernel, true, kernel)) return
        inboxScript?.let {
            it.remove()
            WebViewCompat.removeWebMessageListener(webView, "obserpInboxChannel")
        }
        val origins = setOf("${kernel.scheme}://127.0.0.1:${kernel.port}")
        WebViewCompat.addWebMessageListener(webView, "obserpInboxChannel", origins) { _, message, source, main, _ ->
            if (allowsInbox(source.origin(), inboxPage(), main, kernelOrigin()) &&
                message.type == WebMessageCompat.TYPE_STRING) {
                val raw = message.data ?: return@addWebMessageListener
                if (raw.length <= 256) runCatching { JSONObject(raw) }.getOrNull()?.let(::receiveInbox)
            }
        }
        inboxScript = WebViewCompat.addDocumentStartJavaScript(webView, """
            if (window === top) {
              let inboxScope;
              window.obserpNativeAndroid.inbox = raw => {
                const notice = JSON.parse(raw);
                if (notice.action === 'enable') {
                  if (!navigator.userActivation.isActive || !document.querySelector('.cl-shell')) return;
                  inboxScope = notice.scope;
                }
                if (notice.action === 'reset') inboxScope = undefined;
                window.obserpInboxChannel.postMessage(raw);
              };
              window.obserpOpenInbox = scope => {
                if (scope === inboxScope && document.querySelector('.cl-shell'))
                  window.dispatchEvent(new Event('obserp:open-inbox'));
              };
            }
        """.trimIndent(), origins)
    }

    private fun consentInbox(scope: String) {
        if (scope != inboxScope || !currentInboxPage()) return
        inboxEnabled = notices.areNotificationsEnabled() &&
            notices.getNotificationChannel(INBOX)?.importance != NotificationManager.IMPORTANCE_NONE
        webView.evaluateJavascript("window.dispatchEvent(new CustomEvent('obserp:inbox-consent',{detail:{scope:'$scope',enabled:$inboxEnabled}}))", null)
    }

    private fun receiveInbox(data: JSONObject) {
        val action = data.optString("action")
        if (action == "reset") return resetInbox()
        if (!hasWindowFocus()) return
        val scope = data.optString("scope")
        if (runCatching { UUID.fromString(scope).toString() }.getOrNull() != scope) return
        val thai = resources.configuration.locales[0].language == "th"
        val title = if (thai) "กล่องงาน" else "Inbox"
        if (action == "enable") {
            resetInbox()
            inboxScope = scope
            notices.createNotificationChannel(NotificationChannel(INBOX, title, NotificationManager.IMPORTANCE_HIGH))
            if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                if (pendingInbox != null) return consentInbox(scope)
                pendingInbox = scope
                requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), REQUEST_INBOX)
            } else consentInbox(scope)
        } else if (action == "notify" && scope == inboxScope && inboxEnabled) {
            val count = data.opt("count") as? Int ?: return
            if (count !in 1..200) return
            val token = UUID.randomUUID().toString()
            inboxToken = token
            val tap = Intent(this, MainActivity::class.java).setAction(INBOX).putExtra(INBOX, token)
            val open = PendingIntent.getActivity(this, REQUEST_INBOX, tap, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_CANCEL_CURRENT)
            val notice = Notification.Builder(this, INBOX)
                .setSmallIcon(android.R.drawable.ic_dialog_info)
                .setContentTitle(title)
                .setContentText(if (thai) "มีงานใหม่ $count รายการ" else "New items: $count")
                .setContentIntent(open).setAutoCancel(true).build()
            try {
                notices.notify(REQUEST_INBOX, notice)
            } catch (_: SecurityException) {
                consentInbox(scope)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        val token = inboxToken ?: return
        val scope = inboxScope ?: return
        if (intent.action == INBOX && token == intent.getStringExtra(INBOX) &&
            inboxEnabled && currentInboxPage()) {
            inboxToken = null
            webView.evaluateJavascript("window.obserpOpenInbox?.('$scope')", null)
        }
    }

    override fun onResume() {
        super.onResume()
        recoverKernelIfUnreachable()
    }

    override fun onPause() {
        // Chromium writes cookies to disk only every ~30 s; a kill before that loses the session.
        CookieManager.getInstance().flush()
        super.onPause()
    }

    @Deprecated("Deprecated in Java")
    @Suppress("DEPRECATION")
    override fun onBackPressed() {
        handleBack()
    }

    override fun onDestroy() {
        resetInbox()
        dismissOAuthPopup()
        if (isFinishing && ObserpBridge.isAvailable) {
            ObserpBridge.nativeStop()
        }
        if (this::webView.isInitialized) {
            webView.detachAndDestroy()
        }
        super.onDestroy()
    }

    inner class NativeHostInterface {
        @JavascriptInterface
        fun getInfoJson(): String {
            if (!bridgeCallerTrusted()) return "{}"
            val smallestWidthDp = resources.configuration.smallestScreenWidthDp
            val strongBox = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                packageManager.hasSystemFeature(PackageManager.FEATURE_STRONGBOX_KEYSTORE)
            } else {
                false
            }
            return JSONObject()
                .put("version", if (ObserpBridge.isAvailable) ObserpBridge.nativeVersion() else "2.4.1")
                .put("formFactor", if (smallestWidthDp >= 600) "tablet" else "android")
                .put("hasStrongBox", strongBox)
                .toString()
        }

        @JavascriptInterface
        fun setSecureWindow(enable: Boolean) {
            if (!bridgeCallerTrusted()) return
            runOnUiThread {
                if (enable) {
                    window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
                } else {
                    window.clearFlags(WindowManager.LayoutParams.FLAG_SECURE)
                }
            }
        }

        @JavascriptInterface
        fun setThemeMode(mode: String) {
            if (!bridgeCallerTrusted()) return
            val clean = mode.trim().lowercase()
            val normalized = if (clean == "dark" || clean == "light") clean else "system"
            getSharedPreferences(PREFS_NAME, MODE_PRIVATE)
                .edit()
                .putString(KEY_THEME, normalized)
                .apply()
            runOnUiThread {
                if (!isDestroyed && !isFinishing) {
                    applyNativeTheme(isDarkModeActive())
                }
            }
        }

        @JavascriptInterface
        fun getThemeMode(): String = if (bridgeCallerTrusted()) currentThemePreference() else ""
    }
}
