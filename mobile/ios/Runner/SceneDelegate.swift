import AVFoundation
import VisionKit
import UIKit
import WebKit
import UserNotifications

enum ObserpThemeStore {
  static let key = "obserp_theme_preference"

  /// The shell is dark (Lantern Ledger) unless the user picked light, matching the SPA's native default.
  static func interfaceStyle(for raw: String?) -> UIUserInterfaceStyle {
    raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "light" ? .light : .dark
  }

  static var currentPreference: String {
    UserDefaults.standard.string(forKey: key) ?? "system"
  }

  static func save(_ raw: String) -> UIUserInterfaceStyle {
    let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let normalized = (clean == "dark" || clean == "light") ? clean : "system"
    UserDefaults.standard.set(normalized, forKey: key)
    return interfaceStyle(for: normalized)
  }
}

enum ObserpWebViewPolicy {
  static func inboxCount(_ raw: Any?) -> Int? {
    guard let number = raw as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID(),
      let count = raw as? Int, (1...200).contains(count) else { return nil }
    return count
  }

  /// Top-level documents come only from the kernel loopback or an allowlisted Tailscale origin.
  /// `blob:`/`data:` stay usable inside a page (previews, sub-frames) but may never replace the SPA,
  /// which has no native back button to recover from a raw-file view.
  static func allowsNavigation(to url: URL, mainFrame: Bool, kernelBase: URL?) -> Bool {
    switch url.scheme?.lowercased() {
    case "about":
      return true
    case "blob", "data":
      return !mainFrame
    default:
      return ObserpKernel.allowsNavigation(to: url, kernelBase: kernelBase)
    }
  }

  /// Only an allowlisted top-level document may drive the native bridge — never a sub-frame, and never
  /// the Meta OAuth popup, which inherits this handler through its shared `WKWebViewConfiguration`.
  static func allowsBridgeMessage(scheme: String, host: String, port: Int, mainFrame: Bool, kernelBase: URL?) -> Bool {
    guard mainFrame, let origin = originURL(scheme: scheme, host: host, port: port) else { return false }
    return ObserpKernel.allowsNavigation(to: origin, kernelBase: kernelBase)
  }

  /// `WKSecurityOrigin` reports the scheme's default port as 0.
  static func originURL(scheme: String, host: String, port: Int) -> URL? {
    URL(string: "\(scheme)://\(host)" + (port == 0 ? "" : ":\(port)"))
  }

  private static let metaLoginHosts = ["facebook.com", "fb.com", "instagram.com"]

  /// The popup also shows kernel pages (reports, receipts), which must not claim to be a Facebook login.
  static func popupTitle(for url: URL?) -> String {
    let host = url?.host?.lowercased() ?? ""
    return metaLoginHosts.contains { host == $0 || host.hasSuffix(".\($0)") } ? "Facebook Login — obserp" : "obserp"
  }

  static func shouldDownload(canShowMIMEType: Bool, contentDisposition: String?) -> Bool {
    !canShowMIMEType
      || (contentDisposition?.trimmingCharacters(in: .whitespaces).lowercased().hasPrefix("attachment") ?? false)
  }

  /// Files come only from origins the shell may show; `blob:`/`data:` inherit the creating frame's origin.
  static func allowsDownload(of url: URL, sourceOrigin: URL?, kernelBase: URL?) -> Bool {
    switch url.scheme?.lowercased() {
    case "blob", "data":
      guard let sourceOrigin else { return false }
      return ObserpKernel.allowsNavigation(to: sourceOrigin, kernelBase: kernelBase)
    default:
      return ObserpKernel.allowsNavigation(to: url, kernelBase: kernelBase)
    }
  }

  /// A server-chosen name must stay inside the per-download temp folder.
  static func safeDownloadName(_ raw: String) -> String {
    let name = (raw as NSString).lastPathComponent
      .replacingOccurrences(of: ":", with: "_")
      .trimmingCharacters(in: .whitespacesAndNewlines)
    return ["", ".", "..", "/"].contains(name) ? "download" : name
  }

  /// Strictly matches the embedded kernel's own loopback top-level origin (`http`/`https` `127.0.0.1:<port>`).
  static func isKernelLoopbackOrigin(scheme: String, host: String, port: Int, mainFrame: Bool, kernelBase: URL?) -> Bool {
    guard mainFrame, let base = kernelBase, ObserpKernel.isLoopbackKernelURL(base), let basePort = base.port else { return false }
    return scheme.lowercased() == base.scheme?.lowercased() && host == base.host && port == basePort
  }

  static func allowsPrint(_ body: [String:Any], page: URL?, base: URL?) -> Bool {
    guard body.count == 1, body["action"] as? String == "printDocument", let page, let base,
      ["/finance", "/quotes", "/close"].contains(page.path), page.user == nil, page.password == nil,
      page.host == base.host, page.scheme == base.scheme, page.port == base.port else { return false }
    return ObserpKernel.isLoopbackKernelURL(base)
  }

  static func scannedServer(_ raw: String) -> String? {
    guard raw.utf8.count <= 261, let url = URL(string: raw), allowsRemoteOrigin(url),
      let host = url.host, raw == "https://\(host)",
      host.split(separator: ".", omittingEmptySubsequences: false).allSatisfy({
        $0.range(of: #"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$"#, options: .regularExpression) != nil
      })
    else { return nil }
    return raw
  }

  /// Microphone and camera capture: only the kernel's own loopback page, top frame.
  /// Subframes, Tailnet pages and the OAuth popup never get it.
  static func allowsMediaCapture(
    scheme: String,
    host: String,
    port: Int,
    mainFrame: Bool,
    type: WKMediaCaptureType,
    kernelBase: URL?
  ) -> Bool {
    switch type {
    case .microphone, .camera, .cameraAndMicrophone:
      return isKernelLoopbackOrigin(scheme: scheme, host: host, port: port, mainFrame: mainFrame, kernelBase: kernelBase)
    @unknown default:
      return false
    }
  }

  /// Compatibility wrapper for audio-only microphone checks.
  static func allowsMicrophone(scheme: String, host: String, port: Int, mainFrame: Bool, audioOnly: Bool, kernelBase: URL?) -> Bool {
    audioOnly && allowsMediaCapture(scheme: scheme, host: host, port: port, mainFrame: mainFrame, type: .microphone, kernelBase: kernelBase)
  }

  /// First-use pre-prompt runs once outside tests once the signed-in shell is mounted and mic or camera is undecided.
  static func shouldOfferInitialMediaPermissionPrompt(
    isRunningTests: Bool,
    alreadyPrompted: Bool,
    micStatus: AVAuthorizationStatus,
    cameraStatus: AVAuthorizationStatus,
    shellMounted: Bool = true
  ) -> Bool {
    !isRunningTests && !alreadyPrompted && shellMounted && (micStatus == .notDetermined || cameraStatus == .notDetermined)
  }

  static let viewportContent = "width=device-width, initial-scale=1.0, maximum-scale=1.0, minimum-scale=1.0, user-scalable=no, viewport-fit=cover, interactive-widget=resizes-content"

  static let zoomLockScriptSource = """
    (function(){
      var content = "\(viewportContent)";
      function lockViewport(){
        var meta = document.querySelector('meta[name="viewport"]');
        if (!meta && document.head) {
          meta = document.createElement('meta');
          meta.setAttribute('name', 'viewport');
          document.head.appendChild(meta);
        }
        if (meta && meta.getAttribute('content') !== content) {
          meta.setAttribute('content', content);
        }
      }
      lockViewport();
      if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', lockViewport, { once: true });
      }
      if (!window.__obserpZoomLocked) {
        window.__obserpZoomLocked = true;
        var cancel = function(e){ e.preventDefault(); };
        document.addEventListener('gesturestart', cancel, { passive: false });
        document.addEventListener('gesturechange', cancel, { passive: false });
        document.addEventListener('gestureend', cancel, { passive: false });
      }
    })();
    """

  /// Signals the SPA that native `keyboardLayoutGuide` owns keyboard height so CSS `--vvh` must not double-shrink.
  static let keyboardGuideScriptSource = """
    (function(){
      window.__obserpNativeKbGuide = true;
      function markKbGuide(){
        if (document.documentElement) {
          document.documentElement.dataset.iosKbGuide = '1';
        }
      }
      markKbGuide();
      if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', markKbGuide, { once: true });
      }
    })();
    """

  static func keyboardOpenScript(isOpen: Bool) -> String {
    """
    (function(){
      const root = document.documentElement;
      if (!root) return;
      \(isOpen ? "root.dataset.kbOpen = '1';" : "delete root.dataset.kbOpen;")
      root.style.setProperty('--kb-open', '\(isOpen ? "1" : "0")');
    })();
    """
  }

  static func kernelBridgeScriptSource(origin: String, savedLocale: String?) -> String {
    let saved = savedLocale == "en" ? "'en'" : savedLocale == "th" ? "'th'" : "null"
    return """
      if (location.origin === '\(origin)') {
        let inboxScope;
        Object.defineProperty(window.webkit.messageHandlers, 'obserpInbox', {
          value: {pushEnvironment:'\(WorkPushEnrollment.environment)', postMessage: notice => {
            if (notice.action === 'workEnable' && notice.prompt &&
              (navigator.userActivation?.isActive === false || !document.querySelector('.cl-shell'))) return;
            if (notice.action === 'enable') {
              if (navigator.userActivation?.isActive === false || !document.querySelector('.cl-shell')) return;
              inboxScope = notice.scope;
            }
            if (notice.action === 'reset') inboxScope = undefined;
            window.webkit.messageHandlers.obserpNative.postMessage({action:'inbox', notice});
          }}
        });
        window.obserpOpenInbox = scope => {
          if (scope === inboxScope && document.querySelector('.cl-shell'))
            window.dispatchEvent(new Event('obserp:open-inbox'));
        };
        const key = 'obserp:locale', saved = \(saved);
        if (!sessionStorage.getItem('obserp:locale-restored')) {
          if (saved) localStorage.setItem(key, saved);
          sessionStorage.setItem('obserp:locale-restored', '1');
        }
        new MutationObserver(() => {
          const locale = localStorage.getItem(key);
          if (locale === 'en' || locale === 'th') {
            window.webkit.messageHandlers.obserpNative.postMessage({action: 'setLocale', locale});
          }
        }).observe(document, {subtree: true, attributes: true, attributeFilter: ['lang']});
        let shellNotified = false;
        const notifyShell = () => {
          if (shellNotified || !document.querySelector('.cl-shell')) return false;
          shellNotified = true;
          window.webkit?.messageHandlers?.obserpNative?.postMessage({action: 'shellMounted'});
          return true;
        };
        const watchShell = () => {
          if (notifyShell()) return;
          const shellObs = new MutationObserver(() => {
            if (notifyShell()) shellObs.disconnect();
          });
          shellObs.observe(document.documentElement || document, {childList: true, subtree: true});
        };
        if (document.documentElement) {
          watchShell();
        } else {
          document.addEventListener('DOMContentLoaded', watchShell, {once: true});
        }
      }
      """
  }
}

final class SceneDelegate: UIResponder, UIWindowSceneDelegate {
  var window: UIWindow?

  func scene(
    _ scene: UIScene,
    willConnectTo session: UISceneSession,
    options connectionOptions: UIScene.ConnectionOptions
  ) {
    guard let windowScene = scene as? UIWindowScene else { return }
    let window = UIWindow(windowScene: windowScene)
    window.backgroundColor = ObserpWebViewController.creamStageColor
    window.overrideUserInterfaceStyle = ObserpThemeStore.interfaceStyle(for: ObserpThemeStore.currentPreference)
    window.rootViewController = ObserpWebViewController()
    self.window = window
    window.makeKeyAndVisible()
  }
}

extension UIViewController {
  /// The top of this controller's modal stack, or nil while it is off screen.
  fileprivate var topPresenter: UIViewController? {
    guard viewIfLoaded?.window != nil else { return nil }
    var top: UIViewController = self
    while let next = top.presentedViewController, !next.isBeingDismissed { top = next }
    return top
  }

  /// JS `alert`/`confirm`. WebKit raises if the completion runs twice or never, so off screen answers Cancel at once.
  fileprivate func presentWebDialog(_ message: String, cancellable: Bool, completion: @escaping (Bool) -> Void) {
    var answered = false
    let answer: (Bool) -> Void = { ok in
      guard !answered else { return }
      answered = true
      completion(ok)
    }
    guard let presenter = topPresenter else {
      answer(false)
      return
    }
    let en = UserDefaults.standard.string(forKey: ObserpWebViewController.localeKey) == "en"
    let alert = UIAlertController(title: nil, message: message, preferredStyle: .alert)
    if cancellable {
      alert.addAction(UIAlertAction(title: en ? "Cancel" : "ยกเลิก", style: .cancel) { _ in answer(false) })
    }
    alert.addAction(UIAlertAction(title: en ? "OK" : "ตกลง", style: .default) { _ in answer(true) })
    presenter.present(alert, animated: true)
  }
}

/// Thin native WKWebView host serving the embedded Go `obserpd` v2.1.0 Cream Ledger SPA
/// on iPhone and iPad (exact mobile counterpart to Wails v2 on macOS Desktop).
final class ObserpWebViewController: UIViewController, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, UIScrollViewDelegate,
  WKDownloadDelegate
{
  func webView(_ webView: WKWebView, didReceive challenge: URLAuthenticationChallenge,
    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
    ObserpKernel.shared.handleTrust(challenge, completion: completionHandler)
  }

  private static let handlerName = "obserpNative"
  private static let scanHandler = "obserpScanServer"
  private var printingDocument = false
  private var scanID: UUID?
  private weak var scanSheet: UINavigationController?
  // WKUserContentController retains its handler. Keep the controller free to unregister its observers.
  private final class WeakScriptHandler: NSObject, WKScriptMessageHandler {
    weak var target: ObserpWebViewController?

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
      target?.userContentController(userContentController, didReceive: message)
    }
  }

  private var webView: WKWebView!
  internal var activeWebView: WKWebView? { webView }
  private var splashOverlay: UIView?
  private var splashSpinner: UIActivityIndicatorView?
  /// Set while the kernel error page (or a blank first load) is up, so the next foreground retries the boot.
  private(set) var kernelBootFailed = false
  private var micCaptureObservation: NSKeyValueObservation?
  private var backgroundTask: UIBackgroundTaskIdentifier = .invalid
  private var lastCrashReload: Date?
  /// Each download's file, kept until the share sheet closes.
  private var downloadFiles: [ObjectIdentifier: URL] = [:]

  private static let lightStage = UIColor(red: 0xF6 / 255.0, green: 0xF6 / 255.0, blue: 0xF7 / 255.0, alpha: 1)

  static var creamStageColor: UIColor {
    UIColor { $0.userInterfaceStyle == .dark ? .black : lightStage }
  }

  static var inkColor: UIColor {
    UIColor { $0.userInterfaceStyle == .dark ? lightStage : .black }
  }

  override func viewDidLoad() {
    super.viewDidLoad()
    (UIApplication.shared.delegate as? AppDelegate)?.inboxHost = self
    resetInbox()
    view.backgroundColor = Self.creamStageColor

    let userContent = WKUserContentController()
    let handler = WeakScriptHandler()
    handler.target = self
    userContent.add(handler, name: Self.handlerName)
    userContent.add(handler, name: Self.scanHandler)
    userContent.addUserScript(WKUserScript(
      source: ObserpWebViewPolicy.keyboardGuideScriptSource,
      injectionTime: .atDocumentStart,
      forMainFrameOnly: true
    ))
    let config = WKWebViewConfiguration()
    config.userContentController = userContent
    config.allowsInlineMediaPlayback = true
    config.mediaTypesRequiringUserActionForPlayback = []
    config.preferences.javaScriptCanOpenWindowsAutomatically = true
    config.defaultWebpagePreferences.allowsContentJavaScript = true

    let wv = WKWebView(frame: .zero, configuration: config)
    wv.translatesAutoresizingMaskIntoConstraints = false
    wv.navigationDelegate = self
    wv.uiDelegate = self
    wv.isOpaque = true
    wv.scrollView.bounces = false
    wv.scrollView.alwaysBounceVertical = false
    wv.scrollView.alwaysBounceHorizontal = false
    // WebKit needs the pan recognizer to hand gestures to nested overflow containers.
    wv.scrollView.isScrollEnabled = true
    // One tap reaches the page at once; the outer view is clamped, so status-bar taps have nothing to scroll.
    wv.scrollView.delaysContentTouches = false
    wv.scrollView.canCancelContentTouches = true
    wv.scrollView.scrollsToTop = false
    wv.scrollView.showsVerticalScrollIndicator = false
    wv.scrollView.showsHorizontalScrollIndicator = false
    wv.scrollView.contentInsetAdjustmentBehavior = .never
    wv.scrollView.delegate = self
    wv.scrollView.minimumZoomScale = 1.0
    wv.scrollView.maximumZoomScale = 1.0
    wv.scrollView.bouncesZoom = false
    wv.scrollView.pinchGestureRecognizer?.isEnabled = false
    if #available(iOS 16.4, *) {
      #if DEBUG
      wv.isInspectable = true
      #endif
    }

    view.addSubview(wv)
    let bottomConstraint: NSLayoutConstraint
    if #available(iOS 15.0, *) {
      view.keyboardLayoutGuide.followsUndockedKeyboard = true
      if #available(iOS 17.0, *) {
        view.keyboardLayoutGuide.usesBottomSafeArea = false
      }
      bottomConstraint = wv.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor)
    } else {
      bottomConstraint = wv.bottomAnchor.constraint(equalTo: view.bottomAnchor)
    }
    NSLayoutConstraint.activate([
      wv.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      wv.trailingAnchor.constraint(equalTo: view.trailingAnchor),
      wv.topAnchor.constraint(equalTo: view.topAnchor),
      bottomConstraint,
    ])
    self.webView = wv
    applyStageColors(view.window?.overrideUserInterfaceStyle ?? ObserpThemeStore.interfaceStyle(for: ObserpThemeStore.currentPreference))
    // Hand the microphone back to other apps as soon as the page stops recording.
    micCaptureObservation = wv.observe(\.microphoneCaptureState, options: [.new]) { wv, _ in
      if wv.microphoneCaptureState == .none { Self.deactivateAudioSessionIfNeeded() }
    }

    installSplashOverlay()
    // didFinish normally lifts the splash; this only covers a load that never reports back.
    DispatchQueue.main.asyncAfter(deadline: .now() + 10) { [weak self] in self?.dismissSplashOverlay() }
    bootLocalKernel()
    for name in [UIResponder.keyboardWillShowNotification, UIResponder.keyboardWillHideNotification] {
      NotificationCenter.default.addObserver(self, selector: #selector(keyboardWillChange(_:)), name: name, object: nil)
    }
    NotificationCenter.default.addObserver(
      self,
      selector: #selector(willEnterForeground),
      name: UIApplication.willEnterForegroundNotification,
      object: nil
    )
    NotificationCenter.default.addObserver(
      self,
      selector: #selector(releaseAudioSession),
      name: UIApplication.willResignActiveNotification,
      object: nil
    )
    NotificationCenter.default.addObserver(
      self,
      selector: #selector(didEnterBackground),
      name: UIApplication.didEnterBackgroundNotification,
      object: nil
    )
  }

  @objc private func didEnterBackground() {
    releaseAudioSession()
    guard backgroundTask == .invalid else { return }
    backgroundTask = UIApplication.shared.beginBackgroundTask(withName: "obserp.flush") { [weak self] in
      self?.endBackgroundTask()
    }
  }

  @objc private func willEnterForeground() {
    endBackgroundTask()
    recoverKernelIfUnreachable()
  }

  private func endBackgroundTask() {
    guard backgroundTask != .invalid else { return }
    UIApplication.shared.endBackgroundTask(backgroundTask)
    backgroundTask = .invalid
  }

  isolated deinit {
    resetInbox()
    endBackgroundTask()
    NotificationCenter.default.removeObserver(self)
  }

  /// Pins every surface WebKit can expose (rubber band, under-page, pre-paint) to the shell's theme.
  private func applyStageColors(_ style: UIUserInterfaceStyle) {
    let stage = Self.creamStageColor.resolvedColor(with: UITraitCollection(userInterfaceStyle: style))
    view.backgroundColor = stage
    webView?.backgroundColor = stage
    webView?.underPageBackgroundColor = stage
    webView?.scrollView.backgroundColor = stage
  }

  override func traitCollectionDidChange(_ previous: UITraitCollection?) {
    super.traitCollectionDidChange(previous)
    if traitCollection.userInterfaceStyle != previous?.userInterfaceStyle {
      applyStageColors(traitCollection.userInterfaceStyle)
    }
  }

  @objc private func keyboardWillChange(_ notification: Notification) {
    clampOuterWebViewScrollOffset()
    let isOpen = notification.name == UIResponder.keyboardWillShowNotification
    webView?.evaluateJavaScript(ObserpWebViewPolicy.keyboardOpenScript(isOpen: isOpen))
  }

  /// iOS may reclaim a suspended app's listening socket (TN2277), which leaves the Go kernel running
  /// but unreachable: every request then fails until the app is force-quit.
  @objc func recoverKernelIfUnreachable() {
    if kernelBootFailed {
      bootLocalKernel()
      return
    }
    // After a web process crash `url` is nil while the back-forward item still names the page.
    guard let shown = webView.url ?? webView.backForwardList.currentItem?.url, ObserpKernel.isLoopbackKernelURL(shown)
    else { return }
    guard let base = ObserpKernel.shared.baseURL, base.port == shown.port else {
      // The page outlived its kernel: stopped, or already restarted by another scene.
      bootLocalKernel()
      return
    }
    ObserpKernel.probe(base) { [weak self] alive in
      DispatchQueue.main.async {
        guard let self = self else { return }
        if !alive {
          self.bootLocalKernel(replacing: base)
        } else if self.webView.url == nil {
          // WebKit reloads a crashed page once by itself; this is the way back when it gave up.
          self.webView.reload()
        } else {
          self.scheduleInitialMediaPermissionPromptIfNeeded(for: self.webView.url)
        }
      }
    }
  }

  private func installSplashOverlay() {
    let overlay = UIView()
    overlay.translatesAutoresizingMaskIntoConstraints = false
    overlay.backgroundColor = Self.creamStageColor

    let logo = UIImageView(image: UIImage(named: "LaunchImage"))
    logo.translatesAutoresizingMaskIntoConstraints = false
    logo.contentMode = .scaleAspectFit
    logo.layer.cornerRadius = 16
    logo.clipsToBounds = true

    let spinner = UIActivityIndicatorView(style: .medium)
    spinner.translatesAutoresizingMaskIntoConstraints = false
    spinner.color = Self.inkColor
    spinner.startAnimating()

    overlay.addSubview(logo)
    overlay.addSubview(spinner)
    view.addSubview(overlay)
    NSLayoutConstraint.activate([
      overlay.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      overlay.trailingAnchor.constraint(equalTo: view.trailingAnchor),
      overlay.topAnchor.constraint(equalTo: view.topAnchor),
      overlay.bottomAnchor.constraint(equalTo: view.bottomAnchor),
      logo.centerXAnchor.constraint(equalTo: overlay.centerXAnchor),
      logo.centerYAnchor.constraint(equalTo: overlay.centerYAnchor, constant: -16),
      logo.widthAnchor.constraint(equalToConstant: 80),
      logo.heightAnchor.constraint(equalToConstant: 80),
      spinner.centerXAnchor.constraint(equalTo: overlay.centerXAnchor),
      spinner.topAnchor.constraint(equalTo: logo.bottomAnchor, constant: 18),
    ])
    self.splashOverlay = overlay
    self.splashSpinner = spinner
  }

  private func dismissSplashOverlay() {
    guard let overlay = splashOverlay else { return }
    splashOverlay = nil
    overlay.isUserInteractionEnabled = false
    splashSpinner?.stopAnimating()
    splashSpinner = nil
    UIView.animate(withDuration: 0.2, animations: {
      overlay.alpha = 0
    }, completion: { _ in
      overlay.removeFromSuperview()
    })
  }

  static let localeKey = "obserp_locale_preference"
  private static let mediaPromptedKey = "obserp_media_permissions_prompted_v1"
  private static let audioSessionQueue = DispatchQueue(label: "org.boombignose.obserp.audioSession", qos: .userInitiated)
  private static var audioSessionActivated = false

  private static var isRunningTests: Bool {
    ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
      || ProcessInfo.processInfo.arguments.contains("-UITesting")
  }

  private var isEnglishLocale: Bool {
    UserDefaults.standard.string(forKey: Self.localeKey) == "en"
  }

  private func installKernelScripts(for url: URL) {
    guard let scheme = url.scheme, let port = url.port else { return }
    let scripts = webView.configuration.userContentController
    scripts.removeAllUserScripts()
    scripts.addUserScript(WKUserScript(source: ObserpWebViewPolicy.keyboardGuideScriptSource,
      injectionTime: .atDocumentStart, forMainFrameOnly: true))
    scripts.addUserScript(WKUserScript(source: ObserpWebViewPolicy.zoomLockScriptSource,
      injectionTime: .atDocumentStart, forMainFrameOnly: true))

    // WebKit keys localStorage by port. Restore only the locale on the first document of this kernel.
    let locale = UserDefaults.standard.string(forKey: Self.localeKey)
    let source = ObserpWebViewPolicy.kernelBridgeScriptSource(
      origin: "\(scheme)://127.0.0.1:\(port)",
      savedLocale: locale
    )
    scripts.addUserScript(WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true))
  }

  /// Loads the kernel entry URL; `deadBase` first retires an instance whose listener stopped answering.
  func bootLocalKernel(replacing deadBase: URL? = nil) {
    #if targetEnvironment(simulator)
    if Self.isRunningTests && ProcessInfo.processInfo.arguments.contains("-UITestingOffline") {
      showKernelError("Offline test")
      return
    }
    #endif
    DispatchQueue.global(qos: .userInitiated).async { [weak self] in
      do {
        let entryURL = try ObserpKernel.shared.startEntryURL(replacing: deadBase)
        DispatchQueue.main.async {
          guard let self else { return }
          self.kernelBootFailed = false
          self.installKernelScripts(for: entryURL)
          self.webView.load(URLRequest(url: entryURL))
        }
      } catch {
        DispatchQueue.main.async {
          self?.showKernelError(error.localizedDescription)
        }
      }
    }
  }

  func showKernelError(_ message: String) {
    kernelBootFailed = true
    let escaped = message
      .replacingOccurrences(of: "&", with: "&amp;")
      .replacingOccurrences(of: "<", with: "&lt;")
      .replacingOccurrences(of: ">", with: "&gt;")
    let fallbackHTML = """
      <!doctype html>
      <html lang="en">
      <head>
        <meta charset="utf-8">
        <meta name="viewport" content="width=device-width,initial-scale=1">
        <meta name="color-scheme" content="light dark">
        <style>
          body{font-family:-apple-system,sans-serif;background:#f6f6f7;color:#000000;padding:32px;}
          @media (prefers-color-scheme:dark){body{background:#000000;color:#f6f6f7;}}
        </style>
      </head>
      <body>
        <h2>obserp v2.1.0 Kernel Error</h2>
        <p>\(escaped)</p>
      </body>
      </html>
      """
    dismissSplashOverlay()
    webView?.loadHTMLString(fallbackHTML, baseURL: nil)
  }

  func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
    webView.scrollView.pinchGestureRecognizer?.isEnabled = false
    if webView.scrollView.zoomScale != 1.0 {
      webView.scrollView.setZoomScale(1.0, animated: false)
    }
    clampOuterWebViewScrollOffset()
    dismissSplashOverlay()
    scheduleInitialMediaPermissionPromptIfNeeded(for: webView.url)
  }

  // MARK: - UIScrollViewDelegate (Zoom & Viewport Lock)

  func viewForZooming(in scrollView: UIScrollView) -> UIView? {
    return nil
  }

  func scrollViewWillBeginZooming(_ scrollView: UIScrollView, with view: UIView?) {
    scrollView.pinchGestureRecognizer?.isEnabled = false
  }

  private func clampOuterWebViewScrollOffset() {
    guard let sv = webView?.scrollView else { return }
    if sv.contentOffset != .zero {
      sv.setContentOffset(.zero, animated: false)
    }
  }

  override func viewDidLayoutSubviews() {
    super.viewDidLayoutSubviews()
    // Keyboard layout can change the bounds before WebKit updates its content size.
    clampOuterWebViewScrollOffset()
  }

  func scrollViewDidScroll(_ scrollView: UIScrollView) {
    guard scrollView === webView?.scrollView else { return }
    clampOuterWebViewScrollOffset()
  }

  func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
    dismissSplashOverlay()
  }

  func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
    // The entry load failed before any page committed: only the cream stage is left to show.
    if webView.backForwardList.currentItem == nil {
      kernelBootFailed = true
    }
    dismissSplashOverlay()
  }

  // MARK: - Strict Origin & Navigation Guard

  func webView(
    _ webView: WKWebView,
    decidePolicyFor navigationAction: WKNavigationAction,
    decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
  ) {
    guard let url = navigationAction.request.url else {
      decisionHandler(.cancel)
      return
    }
    // `<a download>`, including the SPA's blob: exports, never replaces the page: it becomes a file.
    if navigationAction.shouldPerformDownload {
      let source = navigationAction.sourceFrame.securityOrigin
      let allowed = ObserpWebViewPolicy.allowsDownload(
        of: url,
        sourceOrigin: ObserpWebViewPolicy.originURL(scheme: source.protocol, host: source.host, port: source.port),
        kernelBase: ObserpKernel.shared.baseURL
      )
      decisionHandler(allowed ? .download : .cancel)
      return
    }
    // A nil target frame is a new-window request, which would become a top-level document.
    let allowed = ObserpWebViewPolicy.allowsNavigation(
      to: url,
      mainFrame: navigationAction.targetFrame?.isMainFrame ?? true,
      kernelBase: ObserpKernel.shared.baseURL
    )
    decisionHandler(allowed ? .allow : .cancel)
  }

  func webView(
    _ webView: WKWebView,
    decidePolicyFor navigationResponse: WKNavigationResponse,
    decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void
  ) {
    let disposition = (navigationResponse.response as? HTTPURLResponse)?.value(forHTTPHeaderField: "Content-Disposition")
    guard ObserpWebViewPolicy.shouldDownload(canShowMIMEType: navigationResponse.canShowMIMEType, contentDisposition: disposition),
      let url = navigationResponse.response.url
    else {
      decisionHandler(.allow)
      return
    }
    let allowed = ObserpWebViewPolicy.allowsDownload(of: url, sourceOrigin: nil, kernelBase: ObserpKernel.shared.baseURL)
    decisionHandler(allowed ? .download : .cancel)
  }

  // MARK: - Downloads (share sheet: Save to Files, AirDrop, Mail…)

  func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
    download.delegate = self
  }

  func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) {
    download.delegate = self
  }

  func download(
    _ download: WKDownload,
    decideDestinationUsing response: URLResponse,
    suggestedFilename: String,
    completionHandler: @escaping (URL?) -> Void
  ) {
    // A fresh folder per download keeps the readable name without clobbering an earlier file.
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
    guard (try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)) != nil else {
      completionHandler(nil)
      return
    }
    let file = folder.appendingPathComponent(ObserpWebViewPolicy.safeDownloadName(suggestedFilename))
    downloadFiles[ObjectIdentifier(download)] = file
    completionHandler(file)
  }

  func downloadDidFinish(_ download: WKDownload) {
    guard let file = downloadFiles.removeValue(forKey: ObjectIdentifier(download)) else { return }
    let folder = file.deletingLastPathComponent()
    guard let presenter = topPresenter else {
      try? FileManager.default.removeItem(at: folder)
      return
    }
    let share = UIActivityViewController(activityItems: [file], applicationActivities: nil)
    // Runs on share, cancel and dismissal alike; every activity has its own copy by then.
    share.completionWithItemsHandler = { _, _, _, _ in try? FileManager.default.removeItem(at: folder) }
    if let popover = share.popoverPresentationController {
      popover.sourceView = presenter.view
      popover.sourceRect = CGRect(x: presenter.view.bounds.midX, y: presenter.view.bounds.midY, width: 0, height: 0)
      popover.permittedArrowDirections = []
    }
    presenter.present(share, animated: true)
  }

  func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
    guard let file = downloadFiles.removeValue(forKey: ObjectIdentifier(download)) else { return }
    try? FileManager.default.removeItem(at: file.deletingLastPathComponent())
  }

  // MARK: - JavaScript dialogs & web process recovery

  func webView(
    _ webView: WKWebView,
    runJavaScriptAlertPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping () -> Void
  ) {
    presentWebDialog(message, cancellable: false) { _ in completionHandler() }
  }

  func webView(
    _ webView: WKWebView,
    runJavaScriptConfirmPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping (Bool) -> Void
  ) {
    presentWebDialog(message, cancellable: true, completion: completionHandler)
  }

  /// Implementing this turns off WebKit's own single reload, so the shell reloads instead, once per crash
  /// burst: a page that keeps crashing stays blank until the next foreground recovery.
  func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
    resetInbox()
    if let last = lastCrashReload, Date().timeIntervalSince(last) < 10 { return }
    lastCrashReload = Date()
    if kernelBootFailed || webView.backForwardList.currentItem == nil {
      bootLocalKernel()
    } else {
      webView.reload()
    }
  }

  func webView(
    _ webView: WKWebView,
    createWebViewWith configuration: WKWebViewConfiguration,
    for navigationAction: WKNavigationAction,
    windowFeatures: WKWindowFeatures
  ) -> WKWebView? {
    if let url = navigationAction.request.url,
      url.absoluteString != "about:blank",
      !allowsOAuthPopupURL(url)
    {
      return nil
    }
    if presentedViewController != nil {
      dismiss(animated: false)
    }
    let popupVC = ObserpOAuthPopupViewController(configuration: configuration)
    popupVC.title = ObserpWebViewPolicy.popupTitle(for: navigationAction.request.url)
    let nav = UINavigationController(rootViewController: popupVC)
    nav.modalPresentationStyle = UIDevice.current.userInterfaceIdiom == .pad ? .formSheet : .pageSheet
    nav.preferredContentSize = CGSize(width: 540, height: 700)
    if #available(iOS 15.0, *), let sheet = nav.sheetPresentationController {
      sheet.detents = [.large()]
      sheet.prefersGrabberVisible = true
      sheet.preferredCornerRadius = 20
    }
    present(nav, animated: true)
    return popupVC.webView
  }

  // MARK: - Microphone & Camera Capture (Voice AI, Voice-to-KB, QR/OCR, Object ID)

  private func presentInitialMediaPermissionIfReady(shellMounted: Bool) {
    guard let url = webView?.url,
      ObserpWebViewPolicy.isKernelLoopbackOrigin(
        scheme: url.scheme ?? "",
        host: url.host ?? "",
        port: url.port ?? 0,
        mainFrame: true,
        kernelBase: ObserpKernel.shared.baseURL
      ),
      ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
        isRunningTests: Self.isRunningTests,
        alreadyPrompted: UserDefaults.standard.bool(forKey: Self.mediaPromptedKey),
        micStatus: AVCaptureDevice.authorizationStatus(for: .audio),
        cameraStatus: AVCaptureDevice.authorizationStatus(for: .video),
        shellMounted: shellMounted
      ),
      presentedViewController == nil,
      viewIfLoaded?.window != nil
    else { return }

    presentInitialMediaPermissionAlert()
  }

  private func scheduleInitialMediaPermissionPromptIfNeeded(for url: URL?) {
    guard let url,
      ObserpWebViewPolicy.isKernelLoopbackOrigin(
        scheme: url.scheme ?? "",
        host: url.host ?? "",
        port: url.port ?? 0,
        mainFrame: true,
        kernelBase: ObserpKernel.shared.baseURL
      ),
      ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
        isRunningTests: Self.isRunningTests,
        alreadyPrompted: UserDefaults.standard.bool(forKey: Self.mediaPromptedKey),
        micStatus: AVCaptureDevice.authorizationStatus(for: .audio),
        cameraStatus: AVCaptureDevice.authorizationStatus(for: .video)
      ),
      presentedViewController == nil,
      viewIfLoaded?.window != nil
    else { return }

    webView.evaluateJavaScript(#"Boolean(document.querySelector(".cl-shell"))"#) { [weak self] result, _ in
      guard let self else { return }
      self.presentInitialMediaPermissionIfReady(shellMounted: (result as? Bool) == true)
    }
  }

  private func presentInitialMediaPermissionAlert() {
    let en = isEnglishLocale
    let alert = UIAlertController(
      title: en ? "Enable Microphone & Camera" : "เปิดสิทธิ์ไมโครโฟนและกล้อง",
      message: en
        ? "Allow obserp to use the Microphone for Voice AI and Voice-to-KB, and the Camera for OCR scanning and Object Identification."
        : "อนุญาตให้ obserp ใช้ไมโครโฟนสำหรับถาม AI ด้วยเสียงและบันทึกเสียงเป็นความรู้ และใช้กล้องสำหรับสแกนเอกสาร OCR และระบุวัตถุ",
      preferredStyle: .alert
    )
    let later = UIAlertAction(title: en ? "Later" : "ไว้ทีหลัง", style: .cancel) { _ in
      UserDefaults.standard.set(true, forKey: Self.mediaPromptedKey)
    }
    let enable = UIAlertAction(title: en ? "Enable" : "เปิดใช้งาน", style: .default) { _ in
      UserDefaults.standard.set(true, forKey: Self.mediaPromptedKey)
      Self.requestMediaAccessSequentially(for: [.audio, .video]) { _ in }
    }
    alert.addAction(later)
    alert.addAction(enable)
    alert.preferredAction = enable
    present(alert, animated: true)
  }

  private func presentMediaSettingsAlert(for deniedTypes: [AVMediaType]) {
    guard presentedViewController == nil, viewIfLoaded?.window != nil else { return }
    let en = isEnglishLocale
    let needsMic = deniedTypes.contains(.audio)
    let needsCam = deniedTypes.contains(.video)
    let title: String
    let message: String
    if needsMic && needsCam {
      title = en ? "Microphone & Camera Access Disabled" : "สิทธิ์ไมโครโฟนและกล้องถูกปิดอยู่"
      message = en
        ? "Please enable Microphone and Camera access for obserp in iOS Settings to use Voice AI, OCR scanning, and Object Identification."
        : "กรุณาเปิดสิทธิ์ไมโครโฟนและกล้องให้ obserp ในการตั้งค่า iOS เพื่อใช้ถาม AI ด้วยเสียง สแกนเอกสาร OCR และระบุวัตถุ"
    } else if needsMic {
      title = en ? "Microphone Access Disabled" : "สิทธิ์ไมโครโฟนถูกปิดอยู่"
      message = en
        ? "Please enable Microphone access for obserp in iOS Settings to use Voice AI and Voice-to-KB."
        : "กรุณาเปิดสิทธิ์ไมโครโฟนให้ obserp ในการตั้งค่า iOS เพื่อใช้ถาม AI ด้วยเสียงและบันทึกเสียงเป็นความรู้"
    } else {
      title = en ? "Camera Access Disabled" : "สิทธิ์กล้องถูกปิดอยู่"
      message = en
        ? "Please enable Camera access for obserp in iOS Settings to scan QR codes, OCR documents, and identify objects."
        : "กรุณาเปิดสิทธิ์กล้องให้ obserp ในการตั้งค่า iOS เพื่อสแกน QR อ่านเอกสาร OCR และระบุวัตถุ"
    }
    let alert = UIAlertController(title: title, message: message, preferredStyle: .alert)
    alert.addAction(UIAlertAction(title: en ? "Cancel" : "ยกเลิก", style: .cancel))
    let openSettings = UIAlertAction(title: en ? "Open Settings" : "เปิดการตั้งค่า", style: .default) { _ in
      Self.openAppSettings()
    }
    alert.addAction(openSettings)
    alert.preferredAction = openSettings
    present(alert, animated: true)
  }

  private static func openAppSettings() {
    guard let url = URL(string: UIApplication.openSettingsURLString) else { return }
    DispatchQueue.main.async {
      UIApplication.shared.open(url)
    }
  }

  private static func configureAudioSessionForVoiceCapture(completion: @escaping () -> Void) {
    audioSessionQueue.async {
      let session = AVAudioSession.sharedInstance()
      try? session.setCategory(.playAndRecord, mode: .default, options: [.defaultToSpeaker, .allowBluetoothHFP])
      if (try? session.setActive(true)) != nil {
        audioSessionActivated = true
      }
      DispatchQueue.main.async(execute: completion)
    }
  }

  private static func deactivateAudioSessionIfNeeded() {
    audioSessionQueue.async {
      guard audioSessionActivated else { return }
      audioSessionActivated = false
      try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }
  }

  @objc private func releaseAudioSession() {
    Self.deactivateAudioSessionIfNeeded()
  }

  private static func requestMediaAccessSequentially(
    for types: [AVMediaType],
    index: Int = 0,
    completion: @escaping (Bool) -> Void
  ) {
    if index >= types.count {
      let allGranted = types.allSatisfy { AVCaptureDevice.authorizationStatus(for: $0) == .authorized }
      DispatchQueue.main.async { completion(allGranted) }
      return
    }
    let mediaType = types[index]
    if AVCaptureDevice.authorizationStatus(for: mediaType) == .notDetermined {
      AVCaptureDevice.requestAccess(for: mediaType) { _ in
        DispatchQueue.main.async {
          requestMediaAccessSequentially(for: types, index: index + 1, completion: completion)
        }
      }
    } else {
      requestMediaAccessSequentially(for: types, index: index + 1, completion: completion)
    }
  }

  private static func mediaAuthorizationStatusString(_ type: AVMediaType) -> String {
    switch AVCaptureDevice.authorizationStatus(for: type) {
    case .authorized:
      return "authorized"
    case .denied:
      return "denied"
    case .restricted:
      return "restricted"
    case .notDetermined:
      return "not_determined"
    @unknown default:
      return "unknown"
    }
  }

  func webView(
    _ webView: WKWebView,
    requestMediaCapturePermissionFor origin: WKSecurityOrigin,
    initiatedByFrame frame: WKFrameInfo,
    type: WKMediaCaptureType,
    decisionHandler: @escaping (WKPermissionDecision) -> Void
  ) {
    guard ObserpWebViewPolicy.allowsMediaCapture(
      scheme: origin.protocol,
      host: origin.host,
      port: origin.port,
      mainFrame: frame.isMainFrame,
      type: type,
      kernelBase: ObserpKernel.shared.baseURL
    ) else {
      decisionHandler(.deny)
      return
    }

    let requiredTypes: [AVMediaType]
    switch type {
    case .microphone:
      requiredTypes = [.audio]
    case .camera:
      requiredTypes = [.video]
    case .cameraAndMicrophone:
      requiredTypes = [.audio, .video]
    @unknown default:
      decisionHandler(.deny)
      return
    }

    let deniedTypes = requiredTypes.filter {
      let status = AVCaptureDevice.authorizationStatus(for: $0)
      return status == .denied || status == .restricted
    }
    if !deniedTypes.isEmpty {
      DispatchQueue.main.async { [weak self] in
        decisionHandler(.deny)
        self?.presentMediaSettingsAlert(for: deniedTypes)
      }
      return
    }

    Self.requestMediaAccessSequentially(for: requiredTypes) { allGranted in
      if allGranted {
        if requiredTypes.contains(.audio) {
          Self.configureAudioSessionForVoiceCapture {
            decisionHandler(.grant)
          }
        } else {
          decisionHandler(.grant)
        }
      } else {
        decisionHandler(.deny)
      }
    }
  }

  private var inboxScope: String?
  private var inboxEnabled = false
  private var workAlertScope: String?
  private var inboxToken: String?
  private let inboxID = "obserp.inbox"

  private var onKernelPage: Bool {
    guard let url = webView.url, let base = ObserpKernel.shared.baseURL else { return false }
    return ObserpKernel.isLoopbackKernelURL(url) && url.scheme == base.scheme && url.port == base.port
  }

  func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
    scanID = nil
    scanSheet?.dismiss(animated: false)
    scanSheet = nil
    resetInbox()
  }

  private func resetInbox(localOnly: Bool = false) {
    if !localOnly { workAlertScope = nil }
    inboxScope = nil
    inboxEnabled = false
    inboxToken = nil
    let center = UNUserNotificationCenter.current()
    center.removePendingNotificationRequests(withIdentifiers: [inboxID])
    center.removeDeliveredNotifications(withIdentifiers: [inboxID])
  }

  func currentInbox(_ request: UNNotificationRequest) -> Bool {
    guard let token = inboxToken else { return false }
    return request.identifier == inboxID && request.content.userInfo["token"] as? String == token
      && inboxEnabled && onKernelPage
  }

  func openInbox(_ request: UNNotificationRequest) {
    guard currentInbox(request), let scope = inboxScope else { return }
    inboxToken = nil
    webView.evaluateJavaScript("window.obserpOpenInbox?.('\(scope)')")
  }

  func openWorkIfReady() {
    guard onKernelPage, workAlertScope != nil,
      let delegate = UIApplication.shared.delegate as? AppDelegate, delegate.pushState.takeTap()
    else { return }
    sendWorkStatus("tap")
  }

  private func sendWorkStatus(_ status: String) {
    guard onKernelPage, let scope = workAlertScope,
      let base = ObserpKernel.shared.baseURL, let port = base.port, base.scheme == "https" else { return }
    webView.callAsyncJavaScript(
      "if(location.origin === origin) window.dispatchEvent(new CustomEvent('obserp:work-push',{detail:{scope,status}}));",
      arguments: ["origin": "https://127.0.0.1:\(port)", "scope": scope, "status": status],
      in: nil, in: .page, completionHandler: nil)
  }

  private func enrollForWork(_ notice: [String: Any]) {
    guard let request = WorkPushEnrollment(notice, build: WorkPushEnrollment.environment),
      request.scope == workAlertScope, onKernelPage,
      let base = ObserpKernel.shared.baseURL, base.scheme == "https", let port = base.port,
      let delegate = UIApplication.shared.delegate as? AppDelegate,
      let topic = Bundle.main.bundleIdentifier else { return }
    delegate.registerPushNotifications(prompt: request.prompt) { [weak self] result in
      guard let self, self.workAlertScope == request.scope, self.onKernelPage, base == ObserpKernel.shared.baseURL else { return }
      guard case .success(let token) = result else {
        if case .failure(let error) = result, (error as NSError).domain == "obserp.push", (error as NSError).code == 3 {
          self.sendWorkStatus("denied")
        } else { self.sendWorkStatus("unavailable") }
        return
      }
      let payload = ["device_token": token, "language": self.isEnglishLocale ? "en" : "th",
                     "topic": topic, "environment": request.environment, "session_id": request.session]
      self.webView.callAsyncJavaScript(WorkPushEnrollment.enroll,
        arguments: ["origin": "https://127.0.0.1:\(port)", "payload": payload, "org": request.org, "site": request.site],
        in: nil, in: .defaultClient) { [weak self] answer in
          guard let self, self.workAlertScope == request.scope, base == ObserpKernel.shared.baseURL else { return }
          guard case .success(let ok) = answer, ok as? Bool == true else {
            self.sendWorkStatus("unavailable")
            return
          }
          delegate.pushState.markEnrollment()
          self.sendWorkStatus("on")
        }
    }
  }

  private func handleInbox(_ notice: [String: Any]) {
    guard let action = notice["action"] as? String else { return }
    if action == "reset" { resetInbox(localOnly: true); return }
    if action == "workReady", onKernelPage, let scope = notice["scope"] as? String, UUID(uuidString: scope) != nil {
      workAlertScope = scope
      openWorkIfReady()
      return
    }
    if action == "workStop", notice["scope"] as? String == workAlertScope {
      workAlertScope = nil
      return
    }
    if action == "workEnable" { enrollForWork(notice); return }
    guard onKernelPage, view.window?.windowScene?.activationState == .foregroundActive,
      let scope = notice["scope"] as? String, UUID(uuidString: scope)?.uuidString.lowercased() == scope else { return }
    let center = UNUserNotificationCenter.current()
    if action == "enable" {
      resetInbox(localOnly: true)
      inboxScope = scope
      center.requestAuthorization(options: [.alert, .sound]) { [weak self] granted, _ in
        DispatchQueue.main.async {
          guard let self, self.inboxScope == scope, self.onKernelPage else { return }
          self.inboxEnabled = granted
          self.webView.evaluateJavaScript("window.dispatchEvent(new CustomEvent('obserp:inbox-consent',{detail:{scope:'\(scope)',enabled:\(granted)}}))")
        }
      }
    } else if action == "notify", inboxEnabled, inboxScope == scope,
      let count = ObserpWebViewPolicy.inboxCount(notice["count"]) {
      let token = UUID().uuidString
      inboxToken = token
      let content = UNMutableNotificationContent()
      content.title = isEnglishLocale ? "Inbox" : "กล่องงาน"
      content.body = isEnglishLocale ? "New items: \(count)" : "มีงานใหม่ \(count) รายการ"
      content.userInfo = ["token": token]
      content.sound = .default
      center.add(UNNotificationRequest(identifier: inboxID, content: content, trigger: nil))
    }
  }

  // MARK: - Native Bridge (`window.webkit.messageHandlers.obserpNative.postMessage(...)`)

  func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
    let origin = message.frameInfo.securityOrigin
    guard message.name == Self.handlerName || message.name == Self.scanHandler,
      message.webView === webView,
      ObserpWebViewPolicy.allowsBridgeMessage(
        scheme: origin.protocol,
        host: origin.host,
        port: origin.port,
        mainFrame: message.frameInfo.isMainFrame,
        kernelBase: ObserpKernel.shared.baseURL
      ),
      let body = message.body as? [String: Any],
      let action = body["action"] as? String
    else { return }

    let requestId = (body["id"] as? String) ?? ""
    let isKernelTopFrame = ObserpWebViewPolicy.isKernelLoopbackOrigin(
      scheme: origin.protocol,
      host: origin.host,
      port: origin.port,
      mainFrame: message.frameInfo.isMainFrame,
      kernelBase: ObserpKernel.shared.baseURL
    )
    if action == "printDocument" {
      guard message.name == Self.handlerName, isKernelTopFrame, onKernelPage, !printingDocument,
        ObserpWebViewPolicy.allowsPrint(body, page: webView.url, base: ObserpKernel.shared.baseURL),
        view.window?.windowScene?.activationState == .foregroundActive, presentedViewController == nil,
        UIPrintInteractionController.isPrintingAvailable else { return }
      // The web app revalidated the document on this tap. Only print the displayed
      // page via print media. Never accept HTML, file names, links or print settings.
      let check = "navigator.userActivation?.isActive === true && document.hasFocus() && !!document.querySelector('body > dialog.doc-window[open]') && !!document.querySelector('body > #obserp-print[data-ready=true] > .doc-paper')"
      printingDocument = true
      webView.evaluateJavaScript(check) { [weak self] result, _ in
        guard let self else { return }
        guard result as? Bool == true, self.onKernelPage,
          ObserpWebViewPolicy.allowsPrint(body, page: self.webView.url, base: ObserpKernel.shared.baseURL),
          self.view.window?.windowScene?.activationState == .foregroundActive, self.presentedViewController == nil
        else { self.printingDocument = false; return }
        let job = UIPrintInteractionController.shared
        let info = UIPrintInfo(dictionary: nil)
        info.outputType = .general
        info.jobName = "ObsERP"
        job.delegate = self
        job.printInfo = info
        job.printFormatter = self.webView.viewPrintFormatter()
        let completion: UIPrintInteractionController.CompletionHandler = { [weak self] printer, _, _ in
          printer.delegate = nil
          printer.printFormatter = nil
          self?.printingDocument = false
          if self?.onKernelPage == true {
            self?.webView.evaluateJavaScript("window.dispatchEvent(new Event('afterprint'))")
          }
        }
        let shown = self.traitCollection.userInterfaceIdiom == .pad
          ? job.present(from: self.webView.bounds, in: self.webView, animated: true, completionHandler: completion)
          : job.present(animated: true, completionHandler: completion)
        if !shown { job.delegate = nil; job.printFormatter = nil; self.printingDocument = false }
      }
      return
    }
    if message.name == Self.scanHandler {
      guard isKernelTopFrame, onKernelPage, action == "scan", body.count == 1 else { return }
      guard scanID == nil, presentedViewController == nil else { return sendScan(["error": "busy"]) }
      guard #available(iOS 16, *), DataScannerViewController.isSupported else {
        return sendScan(["error": "unavailable"])
      }
      let id = UUID()
      scanID = id
      Task { [weak self] in
        let granted = await AVCaptureDevice.requestAccess(for: .video)
        guard let self, self.scanID == id else { return }
        guard granted else { return self.finishScan(["error": "permission"]) }
        self.showScanner()
      }
      return
    }
    switch action {
    case "inbox":
      guard isKernelTopFrame, let notice = body["notice"] as? [String: Any] else { return }
      handleInbox(notice)
    case "setLocale":
      guard let base = ObserpKernel.shared.baseURL, origin.protocol == base.scheme,
        origin.host == base.host, origin.port == base.port,
        let locale = body["locale"] as? String, locale == "en" || locale == "th"
      else { return }
      UserDefaults.standard.set(locale, forKey: Self.localeKey)
    case "shellMounted":
      guard isKernelTopFrame else { return }
      presentInitialMediaPermissionIfReady(shellMounted: true)
    case "version":
      reply(id: requestId, payload: [
        "ok": true,
        "version": ObserpKernel.shared.version,
        "formFactor": UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "ios",
      ])
    case "setTheme":
      let pref = (body["preference"] as? String) ?? "system"
      let style = ObserpThemeStore.save(pref)
      view.window?.overrideUserInterfaceStyle = style
      applyStageColors(style)
      setNeedsStatusBarAppearanceUpdate()
      reply(id: requestId, payload: ["ok": true, "preference": pref])
    case "useLocalKernel":
      bootLocalKernel()
      reply(id: requestId, payload: ["ok": true])
    case "connectRemoteOrigin":
      if let raw = body["origin"] as? String, let url = URL(string: raw), allowsRemoteOrigin(url) {
        webView.load(URLRequest(url: url))
        reply(id: requestId, payload: ["ok": true, "origin": url.absoluteString])
      } else {
        reply(id: requestId, payload: ["ok": false, "error": "untrusted_origin"])
      }
    case "openAuth":
      guard let appDelegate = UIApplication.shared.delegate as? AppDelegate,
        let origin = body["origin"] as? String,
        let authURL = body["url"] as? String
      else {
        reply(id: requestId, payload: ["ok": false, "error": "invalid_arguments"])
        return
      }
      appDelegate.openBrowserAuth(arguments: ["origin": origin, "url": authURL]) { [weak self] res in
        switch res {
        case .success(let callback):
          self?.reply(id: requestId, payload: ["ok": true, "callback": callback])
        case .failure(let err):
          self?.reply(id: requestId, payload: ["ok": false, "error": err.localizedDescription])
        }
      }
    case "registerPush":
      // Older builds returned a device token to the page. Enrollment is now native only.
      reply(id: requestId, payload: ["ok": false, "error": "use_inbox"])
    case "requestMediaPermissions":
      guard isKernelTopFrame else {
        reply(id: requestId, payload: ["ok": false, "error": "untrusted_origin"])
        return
      }
      var requested: [AVMediaType] = []
      if let rawTypes = body["types"] as? [String], !rawTypes.isEmpty {
        for raw in rawTypes {
          switch raw.lowercased() {
          case "microphone", "audio":
            if !requested.contains(.audio) { requested.append(.audio) }
          case "camera", "video":
            if !requested.contains(.video) { requested.append(.video) }
          default:
            break
          }
        }
      }
      if requested.isEmpty {
        requested = [.audio, .video]
      }
      let openSettingsIfDenied = (body["openSettingsIfDenied"] as? Bool) ?? false
      let preDenied = requested.filter {
        let status = AVCaptureDevice.authorizationStatus(for: $0)
        return status == .denied || status == .restricted
      }
      let toPrompt = requested.filter { AVCaptureDevice.authorizationStatus(for: $0) == .notDetermined }
      Self.requestMediaAccessSequentially(for: toPrompt) { [weak self] _ in
        guard let self else { return }
        if openSettingsIfDenied && !preDenied.isEmpty {
          self.presentMediaSettingsAlert(for: preDenied)
        }
        let sendReply: () -> Void = { [weak self] in
          self?.reply(id: requestId, payload: [
            "ok": true,
            "microphone": Self.mediaAuthorizationStatusString(.audio),
            "camera": Self.mediaAuthorizationStatusString(.video),
          ])
        }
        if requested.contains(.audio), AVCaptureDevice.authorizationStatus(for: .audio) == .authorized {
          Self.configureAudioSessionForVoiceCapture(completion: sendReply)
        } else {
          sendReply()
        }
      }
    case "openAppSettings":
      guard isKernelTopFrame else {
        reply(id: requestId, payload: ["ok": false, "error": "untrusted_origin"])
        return
      }
      Self.openAppSettings()
      reply(id: requestId, payload: ["ok": true])
    default:
      reply(id: requestId, payload: ["ok": false, "error": "unknown_action"])
    }
  }

  private func sendScan(_ detail: [String: String]) {
    guard onKernelPage, let base = ObserpKernel.shared.baseURL, let port = base.port, let scheme = base.scheme else { return }
    webView.callAsyncJavaScript(
      "if (location.origin === origin) window.dispatchEvent(new CustomEvent('obserp-server-scan', {detail}));",
      arguments: ["origin": "\(scheme)://127.0.0.1:\(port)", "detail": detail], in: nil, in: .page, completionHandler: nil)
  }

  private func reply(id: String, payload: [String: Any]) {
    guard !id.isEmpty,
      let data = try? JSONSerialization.data(withJSONObject: payload),
      let json = String(data: data, encoding: .utf8)
    else { return }
    let safeID = id.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "'", with: "\\'")
    let js = "window.__obserpNativeReply && window.__obserpNativeReply('\(safeID)', \(json));"
    webView?.evaluateJavaScript(js, completionHandler: nil)
  }
}

@available(iOS 16, *)
extension ObserpWebViewController: DataScannerViewControllerDelegate {
  private func showScanner() {
    guard onKernelPage, presentedViewController == nil, view.window != nil, DataScannerViewController.isAvailable else {
      return finishScan(["error": "unavailable"])
    }
    let scanner = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])])
    scanner.delegate = self
    scanner.navigationItem.leftBarButtonItem = UIBarButtonItem(systemItem: .cancel, primaryAction: UIAction { [weak self] _ in
      self?.finishScan(["error": "cancelled"])
    })
    let sheet = UINavigationController(rootViewController: scanner)
    sheet.modalPresentationStyle = .fullScreen
    scanSheet = sheet
    present(sheet, animated: true) { [weak self] in
      guard let self, self.scanSheet === sheet else { return }
      do { try scanner.startScanning() }
      catch { self.finishScan(["error": "unavailable"]) }
    }
  }

  private func finishScan(_ detail: [String: String]) {
    guard scanID != nil else { return }
    scanID = nil
    (scanSheet?.topViewController as? DataScannerViewController)?.stopScanning()
    scanSheet?.dismiss(animated: true)
    scanSheet = nil
    sendScan(detail)
  }

  func dataScanner(_ scanner: DataScannerViewController, didAdd items: [RecognizedItem], allItems: [RecognizedItem]) {
    guard scanSheet?.topViewController === scanner, case .barcode(let code) = items.first else { return }
    guard let origin = ObserpWebViewPolicy.scannedServer(code.payloadStringValue ?? "") else {
      return finishScan(["error": "invalid"])
    }
    finishScan(["origin": origin])
  }

  func dataScanner(_ scanner: DataScannerViewController, becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable) {
    if scanSheet?.topViewController === scanner { finishScan(["error": "unavailable"]) }
  }
}

/// Compact modal sheet WebView for Meta OAuth inside the app (automatically dismisses on `window.close()`).
final class ObserpOAuthPopupViewController: UIViewController, WKNavigationDelegate, WKUIDelegate {
  func webView(_ webView: WKWebView, didReceive challenge: URLAuthenticationChallenge,
    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
    ObserpKernel.shared.handleTrust(challenge, completion: completionHandler)
  }

  let webView: WKWebView

  init(configuration: WKWebViewConfiguration) {
    self.webView = WKWebView(frame: .zero, configuration: configuration)
    super.init(nibName: nil, bundle: nil)
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) {
    fatalError("init(coder:) has not been implemented")
  }

  override func viewDidLoad() {
    super.viewDidLoad()
    let cream = ObserpWebViewController.creamStageColor
    let ink = ObserpWebViewController.inkColor
    view.backgroundColor = cream

    if title == nil { title = ObserpWebViewPolicy.popupTitle(for: webView.url) }
    if let navBar = navigationController?.navigationBar {
      let appearance = UINavigationBarAppearance()
      appearance.configureWithOpaqueBackground()
      appearance.backgroundColor = cream
      appearance.titleTextAttributes = [.foregroundColor: ink]
      navBar.standardAppearance = appearance
      navBar.scrollEdgeAppearance = appearance
      navBar.tintColor = ink
    }
    navigationItem.leftBarButtonItem = UIBarButtonItem(
      barButtonSystemItem: .close,
      target: self,
      action: #selector(closeTapped)
    )

    webView.translatesAutoresizingMaskIntoConstraints = false
    webView.navigationDelegate = self
    webView.uiDelegate = self
    webView.isOpaque = true
    webView.backgroundColor = cream
    webView.underPageBackgroundColor = cream
    webView.scrollView.backgroundColor = cream
    webView.scrollView.delaysContentTouches = false
    webView.scrollView.canCancelContentTouches = true
    webView.scrollView.scrollsToTop = false
    view.addSubview(webView)
    NSLayoutConstraint.activate([
      webView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      webView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
      webView.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
      // The login form's fields stay above the keyboard.
      webView.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor),
    ])
  }

  func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
    title = ObserpWebViewPolicy.popupTitle(for: webView.url)
  }

  func webView(
    _ webView: WKWebView,
    runJavaScriptAlertPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping () -> Void
  ) {
    presentWebDialog(message, cancellable: false) { _ in completionHandler() }
  }

  func webView(
    _ webView: WKWebView,
    runJavaScriptConfirmPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping (Bool) -> Void
  ) {
    presentWebDialog(message, cancellable: true, completion: completionHandler)
  }

  @objc private func closeTapped() {
    dismiss(animated: true)
  }

  func webView(
    _ webView: WKWebView,
    decidePolicyFor navigationAction: WKNavigationAction,
    decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
  ) {
    guard let url = navigationAction.request.url else {
      decisionHandler(.cancel)
      return
    }
    if url.absoluteString == "about:blank" || allowsOAuthPopupURL(url) {
      decisionHandler(.allow)
    } else {
      decisionHandler(.cancel)
    }
  }

  func webView(
    _ webView: WKWebView,
    requestMediaCapturePermissionFor origin: WKSecurityOrigin,
    initiatedByFrame frame: WKFrameInfo,
    type: WKMediaCaptureType,
    decisionHandler: @escaping (WKPermissionDecision) -> Void
  ) {
    decisionHandler(.deny)
  }

  func webViewDidClose(_ webView: WKWebView) {
    dismiss(animated: true)
  }
}

extension ObserpWebViewController: UIPrintInteractionControllerDelegate {
  func printInteractionController(_ printInteractionController: UIPrintInteractionController,
                                  choosePaper paperList: [UIPrintPaper]) -> UIPrintPaper {
    UIPrintPaper.bestPaper(forPageSize: CGSize(width: 595.28, height: 841.89), withPapersFrom: paperList)
  }
}
