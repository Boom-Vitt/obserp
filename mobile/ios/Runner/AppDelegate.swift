import AuthenticationServices
import Foundation
import Security
import UIKit
import UserNotifications
import WebKit

/// Validates allowed remote origins (private Tailscale HTTPS 443, dev 3443).
func allowsRemoteOrigin(_ url: URL) -> Bool {
  // Credentials are refused like the Go `validateTailscaleOrigin`: `https://evil.com\@node.ts.net` parses as userinfo here.
  guard url.scheme == "https", url.user == nil, url.password == nil,
    let host = url.host?.lowercased(), !host.hasPrefix(".")
  else { return false }
  return host.hasSuffix(".ts.net") && (url.port == nil || url.port == 443 || url.port == 3443)
}

/// Validates allowlisted URLs for compact in-app Meta OAuth popup sheets.
func allowsOAuthPopupURL(_ url: URL) -> Bool {
  guard let scheme = url.scheme?.lowercased(), let host = url.host?.lowercased() else { return false }
  if scheme == "https" {
    if host == "127.0.0.1" {
      return ObserpKernel.allowsNavigation(to: url, kernelBase: ObserpKernel.shared.baseURL)
    }
    if host == "facebook.com" || host.hasSuffix(".facebook.com") ||
      host == "fb.com" || host.hasSuffix(".fb.com") ||
      host == "instagram.com" || host.hasSuffix(".instagram.com")
    {
      return true
    }
    return allowsRemoteOrigin(url)
  }
  if scheme == "http" {
    return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
  }
  return false
}

func authProof(_ value: String) -> Bool {
  value.range(of: "^[A-Za-z0-9_-]{43}$", options: .regularExpression) != nil
}

func authStart(_ arguments: [String: String]) -> (URL, String)? {
  guard Set(arguments.keys) == Set(["origin", "url"]),
    let rawOrigin = arguments["origin"], let origin = URL(string: rawOrigin), allowsRemoteOrigin(origin),
    origin.user == nil, origin.password == nil, origin.query == nil, origin.fragment == nil,
    origin.path.isEmpty || origin.path == "/",
    let rawURL = arguments["url"], let url = URL(string: rawURL),
    url.scheme == origin.scheme, url.host?.lowercased() == origin.host?.lowercased(),
    (url.port ?? 443) == (origin.port ?? 443), url.user == nil, url.password == nil,
    url.path == "/auth/mobile/start", url.fragment == nil,
    let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
    query.count == 2, Set(query.map { $0.name }) == Set(["challenge", "state"]),
    query.allSatisfy({ authProof($0.value ?? "") }),
    let state = query.first(where: { $0.name == "state" })?.value
  else { return nil }
  return (url, state)
}

func validAuthCallback(_ url: URL, state: String) -> Bool {
  guard url.scheme == "obserp-auth", url.host == "complete", url.path.isEmpty,
    url.user == nil, url.password == nil, url.port == nil, url.fragment == nil,
    let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
    query.count == 2, Set(query.map { $0.name }) == Set(["code", "state"]),
    query.first(where: { $0.name == "state" })?.value == state,
    query.allSatisfy({ authProof($0.value ?? "") })
  else { return false }
  return true
}

/// Manages the in-process Go `obserpd` v2.1.0 sovereign daemon C-archive.
final class ObserpKernel: NSObject, URLSessionDelegate {
  static let shared = ObserpKernel()

  private override init() { super.init() }

  private static func takeString(_ ptr: UnsafeMutablePointer<CChar>?) -> String {
    guard let ptr = ptr else { return "" }
    defer { ObserpMobileFreeString(ptr) }
    return String(cString: ptr)
  }

  var version: String {
    Self.takeString(ObserpMobileVersion())
  }

  var baseURL: URL? {
    let raw = Self.takeString(ObserpMobileBaseURL())
    return raw.isEmpty ? nil : URL(string: raw)
  }

  private func storageDirectory() throws -> URL {
    let appSupport = try FileManager.default.url(
      for: .applicationSupportDirectory,
      in: .userDomainMask,
      appropriateFor: nil,
      create: true
    )
    var dir = appSupport.appendingPathComponent("obserp", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    var resourceValues = URLResourceValues()
    resourceValues.isExcludedFromBackup = true
    try? dir.setResourceValues(resourceValues)
    return dir
  }

  private let restartLock = NSLock()

  /// Starts the kernel or returns the running instance's entry URL. `deadBase` first retires an
  /// instance still registered at that base whose listener stopped answering. The lock keeps a second
  /// start out while Go, which releases its own mutex early, is still closing the old instance.
  func startEntryURL(replacing deadBase: URL? = nil) throws -> URL {
    restartLock.lock()
    defer { restartLock.unlock() }
    if let deadBase = deadBase, baseURL == deadBase {
      stop()
    }
    let dataDir = try storageDirectory().path
    let raw = dataDir.withCString { cPath in
      Self.takeString(ObserpMobileStart(UnsafeMutablePointer(mutating: cPath)))
    }
    if raw.hasPrefix("ERR:") {
      let msg = String(raw.dropFirst(4))
      throw NSError(domain: "org.boombignose.bbnMobile.kernel", code: 1, userInfo: [NSLocalizedDescriptionKey: msg])
    }
    guard let url = URL(string: raw), Self.isLoopbackKernelURL(url) else {
      throw NSError(domain: "org.boombignose.bbnMobile.kernel", code: 2, userInfo: [NSLocalizedDescriptionKey: "Invalid kernel URL"])
    }
    return url
  }

  func stop() {
    ObserpMobileStop()
  }

  // The leaf comes from the in-process Go listener. Other origins always use system trust.
  func handleTrust(_ challenge: URLAuthenticationChallenge,
    completion: (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
    let space = challenge.protectionSpace
    guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust,
      let base = baseURL, base.scheme == "https", space.protocol == "https",
      space.host == base.host, space.port == base.port
    else { completion(.performDefaultHandling, nil); return }
    guard let trust = space.serverTrust, let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate],
      let leaf = chain.first, let expected = Data(base64Encoded: Self.takeString(ObserpMobileLoopbackLeaf())),
      (SecCertificateCopyData(leaf) as Data) == expected,
      SecTrustSetAnchorCertificates(trust, [leaf] as CFArray) == errSecSuccess,
      SecTrustSetAnchorCertificatesOnly(trust, true) == errSecSuccess,
      SecTrustEvaluateWithError(trust, nil)
    else { completion(.cancelAuthenticationChallenge, nil); return }
    completion(.useCredential, URLCredential(trust: trust))
  }

  func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
    handleTrust(challenge, completion: completionHandler)
  }

  private lazy var probeSession = URLSession(configuration: .ephemeral, delegate: self, delegateQueue: nil)

  /// Any HTTP answer proves the listener at `base` is alive; only a transport failure counts as dead.
  static func probe(_ base: URL, completion: @escaping (Bool) -> Void) {
    // A cached answer would hide a dead listener.
    var request = URLRequest(url: base.appendingPathComponent("api/mobile/version"), cachePolicy: .reloadIgnoringLocalCacheData)
    request.timeoutInterval = 3
    shared.probeSession.dataTask(with: request) { _, response, _ in completion(response != nil) }.resume()
  }

  /// Both the offline fixture and the TLS relay listen exclusively on an ephemeral IPv4 loopback port.
  static func isLoopbackKernelURL(_ url: URL) -> Bool {
    (url.scheme == "https" || url.scheme == "http") && url.host == "127.0.0.1" && url.port != nil && url.user == nil && url.password == nil
  }

  static func allowsNavigation(to url: URL, kernelBase: URL?) -> Bool {
    if let base = kernelBase, isLoopbackKernelURL(base), isLoopbackKernelURL(url), url.scheme == base.scheme, url.port == base.port {
      return true
    }
    return allowsRemoteOrigin(url)
  }

  func allowsNavigation(to url: URL) -> Bool {
    Self.allowsNavigation(to: url, kernelBase: baseURL)
  }
}

@main
@objc class AppDelegate: UIResponder, UIApplicationDelegate, UNUserNotificationCenterDelegate, ASWebAuthenticationPresentationContextProviding {
  weak var inboxHost: ObserpWebViewController?
  let pushState = MobilePushState()
  private var pushCompletion: ((Result<String, Error>) -> Void)?
  private var pushTimeout: DispatchWorkItem?
  private var authSession: ASWebAuthenticationSession?
  private var authAnchor: ASPresentationAnchor?
  private var authID: UUID?

  func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
    authAnchor ?? ASPresentationAnchor()
  }

  func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    UNUserNotificationCenter.current().delegate = self
    return true
  }

  func application(
    _ application: UIApplication,
    configurationForConnecting connectingSceneSession: UISceneSession,
    options: UIScene.ConnectionOptions
  ) -> UISceneConfiguration {
    let config = UISceneConfiguration(name: "Default Configuration", sessionRole: connectingSceneSession.role)
    config.delegateClass = SceneDelegate.self
    return config
  }

  func applicationWillTerminate(_ application: UIApplication) {
    ObserpKernel.shared.stop()
  }

  func openBrowserAuth(arguments: [String: String], completion: @escaping (Result<String, Error>) -> Void) {
    guard authSession == nil else {
      completion(.failure(NSError(domain: "obserp.auth", code: 1, userInfo: [NSLocalizedDescriptionKey: "auth_busy"])))
      return
    }
    guard let (url, state) = authStart(arguments),
      let anchor = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene })
        .filter({ $0.activationState == .foregroundActive }).flatMap({ $0.windows }).first(where: { $0.isKeyWindow })
    else {
      completion(.failure(NSError(domain: "obserp.auth", code: 2, userInfo: [NSLocalizedDescriptionKey: "auth_unavailable"])))
      return
    }
    authAnchor = anchor
    let id = UUID()
    authID = id
    let session = ASWebAuthenticationSession(url: url, callbackURLScheme: "obserp-auth") { [weak self] callback, error in
      DispatchQueue.main.async {
        guard let self = self, self.authID == id else { return }
        self.authSession = nil
        self.authAnchor = nil
        self.authID = nil
        if let error = error as? ASWebAuthenticationSessionError, error.code == .canceledLogin {
          completion(.failure(NSError(domain: "obserp.auth", code: 3, userInfo: [NSLocalizedDescriptionKey: "auth_cancelled"])))
        } else if let callback = callback, validAuthCallback(callback, state: state) {
          completion(.success(callback.absoluteString))
        } else {
          completion(.failure(NSError(domain: "obserp.auth", code: 4, userInfo: [NSLocalizedDescriptionKey: "auth_failed"])))
        }
      }
    }
    session.presentationContextProvider = self
    session.prefersEphemeralWebBrowserSession = true
    authSession = session
    if !session.start() {
      authSession = nil
      authAnchor = nil
      authID = nil
      completion(.failure(NSError(domain: "obserp.auth", code: 2, userInfo: [NSLocalizedDescriptionKey: "auth_unavailable"])))
    }
  }

  func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    didReceive response: UNNotificationResponse,
    withCompletionHandler completionHandler: @escaping () -> Void
  ) {
    if response.actionIdentifier == UNNotificationDefaultActionIdentifier,
      response.notification.request.trigger is UNPushNotificationTrigger
    {
      DispatchQueue.main.async { [weak self] in
        self?.pushState.queueTap()
        self?.inboxHost?.openWorkIfReady()
        completionHandler()
      }
      return
    } else if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
      let request = response.notification.request
      DispatchQueue.main.async { [weak self] in
        self?.inboxHost?.openInbox(request)
        completionHandler()
      }
      return
    }
    completionHandler()
  }

  func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    willPresent notification: UNNotification,
    withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
  ) {
    DispatchQueue.main.async { [weak self] in
      let show = notification.request.trigger is UNPushNotificationTrigger
        || self?.inboxHost?.currentInbox(notification.request) == true
      completionHandler(show ? [.banner, .list, .sound] : [])
    }
  }

  func registerPushNotifications(prompt: Bool, completion: @escaping (Result<String, Error>) -> Void) {
    guard pushCompletion == nil else {
      completion(.failure(NSError(domain: "obserp.push", code: 1, userInfo: [NSLocalizedDescriptionKey: "push_busy"])))
      return
    }
    pushCompletion = completion
    let timeout = DispatchWorkItem { [weak self] in
      self?.finishPush(.failure(NSError(domain: "obserp.push", code: 2, userInfo: [NSLocalizedDescriptionKey: "push_timeout"])))
    }
    pushTimeout = timeout
    DispatchQueue.main.asyncAfter(deadline: .now() + 20, execute: timeout)

    let proceed: (Bool) -> Void = { [weak self] allowed in
      DispatchQueue.main.async {
        guard let self = self, self.pushCompletion != nil else { return }
        if allowed {
          UIApplication.shared.registerForRemoteNotifications()
        } else {
          self.finishPush(.failure(NSError(domain: "obserp.push", code: 3, userInfo: [NSLocalizedDescriptionKey: "push_denied"])))
        }
      }
    }

    if prompt {
      UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound]) { allowed, _ in proceed(allowed) }
    } else {
      UNUserNotificationCenter.current().getNotificationSettings { settings in
        proceed([.authorized, .provisional, .ephemeral].contains(settings.authorizationStatus))
      }
    }
  }

  private func finishPush(_ result: Result<String, Error>) {
    pushTimeout?.cancel()
    pushTimeout = nil
    let cb = pushCompletion
    pushCompletion = nil
    cb?(result)
  }

  func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
    let hex = deviceToken.map { String(format: "%02x", $0) }.joined()
    finishPush(.success(hex))
  }

  func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
    finishPush(.failure(error))
  }
}
