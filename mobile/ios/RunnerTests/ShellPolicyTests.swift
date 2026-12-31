import AVFoundation
import UIKit
import WebKit
import XCTest
@testable import Runner

/// Pure contracts of the native shell: which origins may load, who may call the bridge, and what
/// Info.plist, the theme store and the viewport promise to the SPA. None of these need a live WebView.
final class ShellPolicyTests: XCTestCase {
  func testPrintOnlyCurrentKernelFinanceForms() {
    let base = URL(string: "http://127.0.0.1:52301")!
    let body = ["action": "printDocument"]
    for path in ["/finance", "/quotes", "/close"] {
      XCTAssertTrue(ObserpWebViewPolicy.allowsPrint(body, page: base.appendingPathComponent(path), base: base))
    }
    for url in ["http://127.0.0.1:52301/ai","http://127.0.0.1:52302/finance","https://host.example/quotes"] {
      XCTAssertFalse(ObserpWebViewPolicy.allowsPrint(body, page: URL(string:url), base: base))
    }
    XCTAssertFalse(ObserpWebViewPolicy.allowsPrint(["action":"printDocument","html":"no"],
      page:base.appendingPathComponent("finance"),base:base))
  }

  func testServerScanAcceptsOnlyBarePrivateHTTPSOrigins() {
    let server = "https://mac-book.tail123.ts.net"
    XCTAssertEqual(ObserpWebViewPolicy.scannedServer(server), server)
    for bad in ["", "http://mac-book.tail123.ts.net", "https://erp.example.com",
      "https://user@mac.tail.ts.net", "https://bad..tail.ts.net", "https://-host.tail.ts.net",
      "https://a%2Eb.ts.net", "https://localhost", "https://127.0.0.1", "https://ts.net",
      server + ":3447", server + ":10000", server + ":443", server + "/login",
      server + "?token=x", server + "#x", server + "\n", server + ".other.org"] {
      XCTAssertNil(ObserpWebViewPolicy.scannedServer(bad))
    }
  }

  func testWorkPushEnrollmentChecksBuildAndWorkspace() throws {
    let input: [String: Any] = ["scope": UUID().uuidString, "session": UUID().uuidString,
      "org": UUID().uuidString, "site": "00001", "environment": "production", "prompt": true]
    XCTAssertEqual(WorkPushEnrollment(input, build: "production")?.site, "00001")
    XCTAssertNil(WorkPushEnrollment(input, build: "sandbox"))
    XCTAssertNil(WorkPushEnrollment(input, build: ""))
    for (key,value) in [("org","not-an-org"), ("session",""), ("scope","bad"), ("site","00001\nX-Test: 0"), ("site","/url")] {
      var invalid = input
      invalid[key] = value
      XCTAssertNil(WorkPushEnrollment(invalid, build: "production"))
    }
    let config = try XCTUnwrap(Bundle(for: AppDelegate.self).object(forInfoDictionaryKey: "ObserpPushEnvironment") as? String)
    XCTAssertTrue(["development","production"].contains(config))
    let state = MobilePushState()
    XCTAssertFalse(state.takeTap())
    state.queueTap()
    XCTAssertTrue(state.takeTap())
    XCTAssertFalse(state.takeTap())
  }

  func testInboxAggregateBounds() {
    for value: Any in [true, 0, -1, 201, 1.5, "1"] as [Any] {
      XCTAssertNil(ObserpWebViewPolicy.inboxCount(value))
    }
    for count in [1, 200] {
      XCTAssertEqual(ObserpWebViewPolicy.inboxCount(NSNumber(value: count)), count)
    }
  }

  private let kernel = URL(string: "http://127.0.0.1:54321")!

  private func allows(_ raw: String, mainFrame: Bool = true, kernelBase: URL? = URL(string: "http://127.0.0.1:54321")) -> Bool {
    guard let url = URL(string: raw) else { return false }
    return ObserpWebViewPolicy.allowsNavigation(to: url, mainFrame: mainFrame, kernelBase: kernelBase)
  }

  // MARK: - Navigation origin policy

  func testAllowsOnlyTheKernelLoopbackPort() {
    XCTAssertTrue(allows("http://127.0.0.1:54321/assistant"))
    XCTAssertTrue(allows("http://127.0.0.1:54321/auth/mobile-bootstrap?token=abc"))
    XCTAssertTrue(allows("http://127.0.0.1:54321/api/ai/ocr", mainFrame: false))

    for raw in [
      "http://127.0.0.1:54322/assistant",  // another app's loopback listener
      "http://127.0.0.1/assistant",
      "http://localhost:54321/assistant",
      "http://[::1]:54321/assistant",
      "http://0.0.0.0:54321/assistant",
      "https://127.0.0.1:54321/assistant",
      "http://user@127.0.0.1:54321/assistant",
      "http://127.0.0.1.evil.com:54321/assistant",
    ] {
      XCTAssertFalse(allows(raw), raw)
    }
  }

  func testLoopbackFailsClosedWithoutATrustedKernelBase() {
    XCTAssertFalse(allows("http://127.0.0.1:54321/assistant", kernelBase: nil))
    // A kernel that reported anything but http://127.0.0.1:<port> must not widen the allowlist.
    for base in ["http://192.168.1.10:54321", "http://0.0.0.0:54321", "http://localhost:54321", "https://127.0.0.1", "http://127.0.0.1"] {
      XCTAssertFalse(allows(base + "/assistant", kernelBase: URL(string: base)), base)
    }
  }

  func testKernelEntryURLMustBeLoopback() {
    XCTAssertTrue(ObserpKernel.isLoopbackKernelURL(kernel))
    XCTAssertTrue(ObserpKernel.isLoopbackKernelURL(URL(string: "http://127.0.0.1:54321/auth/mobile-bootstrap?token=abc")!))
    for raw in ["http://127.0.0.1", "https://127.0.0.1", "http://localhost:54321", "http://192.168.1.10:54321", "http://u:p@127.0.0.1:54321", "https://erp.example.ts.net"] {
      XCTAssertFalse(ObserpKernel.isLoopbackKernelURL(URL(string: raw)!), raw)
    }
  }

  func testSharedKernelRequiresMatchingHTTPSOrigin() {
    let base = URL(string: "https://127.0.0.1:54321")!
    XCTAssertTrue(allows("https://127.0.0.1:54321/assistant", kernelBase: base))
    XCTAssertFalse(allows("http://127.0.0.1:54321/assistant", kernelBase: base))
    XCTAssertFalse(allows("https://127.0.0.1:54322/assistant", kernelBase: base))
  }

  func testRejectsCleartextNonLoopback() {
    for raw in [
      "http://192.168.1.10:3200/assistant",
      "http://10.0.0.5/",
      "http://100.64.0.1:3200/",  // Tailscale CGNAT address without TLS
      "http://macbook-pro.local:3200/",
      "http://erp.example.ts.net/",
      "http://erp.example.ts.net:443/",
      "http://obserp-dev.example.ts.net:10000/",
      "http://example.com/",
    ] {
      XCTAssertFalse(allows(raw), raw)
      XCTAssertFalse(allows(raw, mainFrame: false), raw)
    }
  }

  func testRejectsPublicCloudAndLookalikeHosts() {
    for raw in [
      "https://example.com/",
      "https://obserp.vercel.app/",
      "https://abcd.supabase.co/",
      "https://storage.googleapis.com/bucket/x",
      "https://s3.amazonaws.com/bucket/x",
      "https://obserp.azurewebsites.net/",
      "https://www.facebook.com/",  // only the OAuth popup may show Meta
      "https://ts.net/",
      "https://.ts.net/",
      "https://evilts.net/",
      "https://erp.ts.net.evil.com/",
      "https://erp.ts.net%2eevil.com/",
      "https://erp.example.ts.net./",
      "https://example.com/?next=https://erp.example.ts.net",
      "https://example.com/#.ts.net",
      "https://erp.example.ts.net@evil.com/",
      "https://evil.com\\@erp.example.ts.net/",
      "https://user:pw@erp.example.ts.net/",
    ] {
      XCTAssertFalse(allows(raw), raw)
      XCTAssertFalse(allows(raw, mainFrame: false), raw)
    }
  }

  func testRejectsNonWebSchemes() {
    for raw in [
      "file:///etc/passwd",
      "javascript:alert(1)",
      "tel:191",
      "mailto:someone@example.com",
      "itms-apps://apps.apple.com/app/id1",
      "obserp-auth://complete?code=x&state=y",
      "ftp://erp.example.ts.net/",
      "wss://erp.example.ts.net/ws",
    ] {
      XCTAssertFalse(allows(raw), raw)
    }
  }

  func testAllowsOnlySupportedTailscalePorts() {
    for raw in [
      "https://erp.example.ts.net",
      "https://erp.example.ts.net:443/assistant?tab=1",
      "https://ERP.Example.TS.NET/",
      "https://erp.example.ts.net:3443/",  // dev link
    ] {
      XCTAssertTrue(allows(raw), raw)
      XCTAssertTrue(allows(raw, kernelBase: nil), raw)
    }
    for raw in [
      "https://erp.example.ts.net:3447/",
      "https://obserp-dev.example.ts.net:3447/",
      "https://obserp-dev.example.ts.net:10000/",
      "https://erp.example.ts.net:10000/",
      "https://erp.example.ts.net:8443/",
      "https://erp.example.ts.net:11434/",  // the AI relay is for the Go kernel, never the WebView
      "https://erp.example.ts.net:80/",
    ] {
      XCTAssertFalse(allows(raw), raw)
    }
  }

  func testBlobAndDataNeverReplaceTheTopLevelDocument() {
    for raw in ["blob:http://127.0.0.1:54321/3f0c", "data:application/json,1", "data:text/html,hello"] {
      XCTAssertFalse(allows(raw, mainFrame: true), raw)
      XCTAssertTrue(allows(raw, mainFrame: false), raw)
    }
    XCTAssertTrue(allows("about:blank", mainFrame: true))  // kernel error page and popup bootstrap
    XCTAssertTrue(allows("about:srcdoc", mainFrame: false))
  }

  // MARK: - Microphone origin

  private func mic(_ scheme: String, _ host: String, _ port: Int, mainFrame: Bool = true, audioOnly: Bool = true, kernelBase: URL? = URL(string: "http://127.0.0.1:54321")) -> Bool {
    ObserpWebViewPolicy.allowsMicrophone(scheme: scheme, host: host, port: port, mainFrame: mainFrame, audioOnly: audioOnly, kernelBase: kernelBase)
  }

  func testMicrophoneOnlyForTheKernelLoopbackPage() {
    XCTAssertTrue(mic("http", "127.0.0.1", 54321))
    XCTAssertTrue(mic("HTTP", "127.0.0.1", 54321))

    XCTAssertFalse(mic("http", "127.0.0.1", 54321, mainFrame: false))
    XCTAssertFalse(mic("http", "127.0.0.1", 54321, audioOnly: false))  // camera or camera+mic
    XCTAssertFalse(mic("http", "127.0.0.1", 54321, kernelBase: nil))
    XCTAssertFalse(mic("http", "127.0.0.1", 54322))
    XCTAssertFalse(mic("http", "localhost", 54321))
    XCTAssertFalse(mic("https", "127.0.0.1", 54321))
    // Tailnet pages may use the bridge but never the microphone.
    XCTAssertFalse(mic("https", "erp.example.ts.net", 0))
    XCTAssertFalse(mic("https", "obserp-dev.example.ts.net", 10000))
    XCTAssertFalse(mic("", "", 0))
  }

  private func media(
    _ scheme: String,
    _ host: String,
    _ port: Int,
    mainFrame: Bool = true,
    type: WKMediaCaptureType,
    kernelBase: URL? = URL(string: "http://127.0.0.1:54321")
  ) -> Bool {
    ObserpWebViewPolicy.allowsMediaCapture(
      scheme: scheme,
      host: host,
      port: port,
      mainFrame: mainFrame,
      type: type,
      kernelBase: kernelBase
    )
  }

  func testMediaCaptureAllowsMicAndCameraOnlyForKernelLoopbackPage() {
    let httpsKernel = URL(string: "https://127.0.0.1:54321")!
    for captureType in [WKMediaCaptureType.microphone, .camera, .cameraAndMicrophone] {
      XCTAssertTrue(media("http", "127.0.0.1", 54321, type: captureType))
      XCTAssertTrue(media("HTTP", "127.0.0.1", 54321, type: captureType))
      XCTAssertTrue(media("https", "127.0.0.1", 54321, type: captureType, kernelBase: httpsKernel))

      XCTAssertFalse(media("http", "127.0.0.1", 54321, mainFrame: false, type: captureType))
      XCTAssertFalse(media("http", "127.0.0.1", 54321, type: captureType, kernelBase: nil))
      XCTAssertFalse(media("http", "localhost", 54321, type: captureType, kernelBase: URL(string: "http://localhost:54321")))
      XCTAssertFalse(media("https", "erp.example.ts.net", 443, type: captureType, kernelBase: URL(string: "https://erp.example.ts.net:443")))
      XCTAssertFalse(media("http", "127.0.0.1", 54322, type: captureType))
      XCTAssertFalse(media("http", "localhost", 54321, type: captureType))
      XCTAssertFalse(media("https", "127.0.0.1", 54321, type: captureType))
      XCTAssertFalse(media("http", "127.0.0.1", 54321, type: captureType, kernelBase: httpsKernel))
      XCTAssertFalse(media("https", "erp.example.ts.net", 0, type: captureType))
      XCTAssertFalse(media("https", "obserp-dev.example.ts.net", 10000, type: captureType))
      for oauthHost in ["www.facebook.com", "m.facebook.com", "fb.com", "www.instagram.com"] {
        XCTAssertFalse(media("https", oauthHost, 0, type: captureType), oauthHost)
      }
      XCTAssertFalse(media("", "", 0, type: captureType))
    }
  }

  func testShouldOfferInitialMediaPermissionPromptPolicy() {
    // Never prompt under XCTest / UI testing.
    XCTAssertFalse(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: true, alreadyPrompted: false, micStatus: .notDetermined, cameraStatus: .notDetermined
    ))
    // Never nag once already prompted.
    XCTAssertFalse(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: true, micStatus: .notDetermined, cameraStatus: .notDetermined
    ))
    // Never prompt if both microphone and camera are already decided.
    let decided: [AVAuthorizationStatus] = [.authorized, .denied, .restricted]
    for micStatus in decided {
      for cameraStatus in decided {
        XCTAssertFalse(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
          isRunningTests: false, alreadyPrompted: false, micStatus: micStatus, cameraStatus: cameraStatus
        ))
      }
    }
    // Never prompt on the login screen before the signed-in shell (.cl-shell) mounts.
    XCTAssertFalse(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .notDetermined, cameraStatus: .notDetermined, shellMounted: false
    ))
    // Prompt when not in tests, not yet prompted, shell is mounted, and either mic or camera is still notDetermined.
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .notDetermined, cameraStatus: .notDetermined, shellMounted: true
    ))
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .notDetermined, cameraStatus: .authorized
    ))
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .notDetermined, cameraStatus: .denied
    ))
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .authorized, cameraStatus: .notDetermined
    ))
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .denied, cameraStatus: .notDetermined
    ))
    XCTAssertTrue(ObserpWebViewPolicy.shouldOfferInitialMediaPermissionPrompt(
      isRunningTests: false, alreadyPrompted: false, micStatus: .restricted, cameraStatus: .notDetermined
    ))
  }

  func testKernelBridgeScriptWatchesSignedInShellAndDisconnectsOnceFired() {
    let script = ObserpWebViewPolicy.kernelBridgeScriptSource(
      origin: "http://127.0.0.1:54321",
      savedLocale: "th"
    )
    XCTAssertTrue(script.contains("location.origin === 'http://127.0.0.1:54321'"))
    XCTAssertTrue(script.contains("saved = 'th'"))
    XCTAssertTrue(script.contains("document.querySelector('.cl-shell')"))
    XCTAssertTrue(script.contains("MutationObserver"))
    XCTAssertTrue(script.contains("action: 'shellMounted'"))
    XCTAssertTrue(script.contains("disconnect()"))

    let enScript = ObserpWebViewPolicy.kernelBridgeScriptSource(
      origin: "https://127.0.0.1:54321",
      savedLocale: "en"
    )
    XCTAssertTrue(enScript.contains("location.origin === 'https://127.0.0.1:54321'"))
    XCTAssertTrue(enScript.contains("saved = 'en'"))

    let defaultScript = ObserpWebViewPolicy.kernelBridgeScriptSource(
      origin: "http://127.0.0.1:54321",
      savedLocale: nil
    )
    XCTAssertTrue(defaultScript.contains("saved = null"))
  }

  // MARK: - Native bridge origin

  private func bridge(_ scheme: String, _ host: String, _ port: Int, mainFrame: Bool = true, kernelBase: URL? = URL(string: "http://127.0.0.1:54321")) -> Bool {
    ObserpWebViewPolicy.allowsBridgeMessage(scheme: scheme, host: host, port: port, mainFrame: mainFrame, kernelBase: kernelBase)
  }

  func testBridgeAcceptsOnlyAllowlistedTopLevelOrigins() {
    XCTAssertTrue(bridge("http", "127.0.0.1", 54321))
    XCTAssertTrue(bridge("https", "erp.example.ts.net", 0))
    XCTAssertTrue(bridge("https", "erp.example.ts.net", 3443))
    XCTAssertFalse(bridge("https", "erp.example.ts.net", 3447))
    XCTAssertFalse(bridge("https", "obserp-dev.example.ts.net", 3447))
    XCTAssertFalse(bridge("https", "obserp-dev.example.ts.net", 10000))

    XCTAssertFalse(bridge("http", "127.0.0.1", 54321, mainFrame: false))
    XCTAssertFalse(bridge("https", "erp.example.ts.net", 0, mainFrame: false))
    XCTAssertFalse(bridge("http", "127.0.0.1", 54321, kernelBase: nil))
    XCTAssertFalse(bridge("http", "127.0.0.1", 54322))
    XCTAssertFalse(bridge("http", "localhost", 54321))
    XCTAssertFalse(bridge("http", "erp.example.ts.net", 0))
    XCTAssertFalse(bridge("https", "example.com", 0))
    XCTAssertFalse(bridge("", "", 0))  // opaque origin: data: documents, sandboxed frames
    XCTAssertFalse(bridge("file", "", 0))
    // The Meta OAuth popup shares the bridge handler through its WKWebViewConfiguration.
    for host in ["www.facebook.com", "m.facebook.com", "fb.com", "www.instagram.com"] {
      XCTAssertFalse(bridge("https", host, 0), host)
    }
  }

  // MARK: - Info.plist

  private var info: [String: Any] { Bundle(for: AppDelegate.self).infoDictionary ?? [:] }

  func testAppTransportSecurityAllowsOnlyLoopbackCleartext() throws {
    let ats = try XCTUnwrap(info["NSAppTransportSecurity"] as? [String: Any])
    XCTAssertEqual(ats["NSAllowsArbitraryLoads"] as? Bool, false)
    XCTAssertEqual(ats["NSAllowsLocalNetworking"] as? Bool, true)
    // Any further key (web-content or media exemptions, per-domain exceptions) would weaken TLS for *.ts.net.
    XCTAssertEqual(Set(ats.keys), ["NSAllowsArbitraryLoads", "NSAllowsLocalNetworking"])
  }

  func testCameraAndPhotoUsageDescriptionsAreBilingual() throws {
    let thai = CharacterSet(charactersIn: "\u{0E00}"..."\u{0E7F}")
    for key in ["NSCameraUsageDescription", "NSPhotoLibraryUsageDescription", "NSPhotoLibraryAddUsageDescription"] {
      // iOS kills the app the moment the WKWebView file picker opens the camera without this string.
      let text = try XCTUnwrap(info[key] as? String, key)
      XCTAssertNotNil(text.rangeOfCharacter(from: thai), "\(key) needs Thai copy")
      XCTAssertNotNil(text.range(of: "[A-Za-z]{4,}", options: .regularExpression), "\(key) needs English copy")
    }
    for key in ["NSCameraUsageDescription", "NSPhotoLibraryUsageDescription"] {
      XCTAssertTrue((info[key] as? String)?.contains("OCR") == true, "\(key) must name the OCR purpose")
    }
  }

  func testMicrophoneUsageDescriptionIsBilingual() throws {
    let thai = CharacterSet(charactersIn: "\u{0E00}"..."\u{0E7F}")
    let text = try XCTUnwrap(info["NSMicrophoneUsageDescription"] as? String, "NSMicrophoneUsageDescription")
    XCTAssertNotNil(text.rangeOfCharacter(from: thai), "NSMicrophoneUsageDescription needs Thai copy")
    XCTAssertNotNil(text.range(of: "[A-Za-z]{4,}", options: .regularExpression), "NSMicrophoneUsageDescription needs English copy")
  }

  // MARK: - Dark mode and viewport

  private func hex(_ color: UIColor?, _ style: UIUserInterfaceStyle) -> String {
    var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
    color?.resolvedColor(with: UITraitCollection(userInterfaceStyle: style)).getRed(&r, green: &g, blue: &b, alpha: &a)
    return String(format: "#%02x%02x%02x", Int((r * 255).rounded()), Int((g * 255).rounded()), Int((b * 255).rounded()))
  }

  func testStageColorsMatchTheSpaThemeInLightAndDark() {
    XCTAssertEqual(hex(ObserpWebViewController.creamStageColor, .light), "#f6f6f7")
    XCTAssertEqual(hex(ObserpWebViewController.creamStageColor, .dark), "#000000")
    XCTAssertEqual(hex(ObserpWebViewController.inkColor, .light), "#000000")
    XCTAssertEqual(hex(ObserpWebViewController.inkColor, .dark), "#f6f6f7")

    let launch = UIColor(named: "StageBackground", in: Bundle(for: AppDelegate.self), compatibleWith: nil)
    // The system picks the launch appearance before the shell reads the saved preference.
    XCTAssertEqual(hex(launch, .light), "#f6f6f7")
    XCTAssertEqual(hex(launch, .dark), "#000000")
  }

  func testThemeStoreNormalizesAndPersistsThePreference() {
    let original = ObserpThemeStore.currentPreference
    defer { _ = ObserpThemeStore.save(original) }

    XCTAssertEqual(ObserpThemeStore.save(" DARK\n"), .dark)
    XCTAssertEqual(ObserpThemeStore.currentPreference, "dark")
    XCTAssertEqual(ObserpThemeStore.save("Light"), .light)
    XCTAssertEqual(ObserpThemeStore.currentPreference, "light")
    for unknown in ["system", "sepia", ""] {
      XCTAssertEqual(ObserpThemeStore.save(unknown), .dark, unknown)
      XCTAssertEqual(ObserpThemeStore.currentPreference, "system", unknown)
    }
  }

  func testViewportKeepsSafeAreaCoverWhileLockingZoom() {
    let viewport = ObserpWebViewPolicy.viewportContent
    // Without viewport-fit=cover every env(safe-area-inset-*) in the SPA resolves to 0.
    for token in ["viewport-fit=cover", "width=device-width", "initial-scale=1.0", "user-scalable=no"] {
      XCTAssertTrue(viewport.contains(token), token)
    }
    let script = ObserpWebViewPolicy.zoomLockScriptSource
    XCTAssertTrue(script.contains("var content = \"\(viewport)\";"))
    XCTAssertTrue(script.contains("meta[name=\"viewport\"]"))
    // Non-passive document touchmove disables WebKit async scrolling app-wide; UIScrollView locks pinch natively.
    XCTAssertFalse(script.contains("touchmove"))
    // The SPA's own meta asks the keyboard to resize content; the lock must not rewrite that away.
    XCTAssertTrue(viewport.contains("interactive-widget=resizes-content"))
  }

  // MARK: - Popup title

  func testPopupTitleNamesFacebookOnlyForMetaLogins() {
    for raw in ["https://www.facebook.com/dialog/oauth", "https://m.facebook.com/login", "https://fb.com/x", "https://www.instagram.com/accounts/login"] {
      XCTAssertEqual(ObserpWebViewPolicy.popupTitle(for: URL(string: raw)), "Facebook Login — obserp", raw)
    }
    for raw in ["http://127.0.0.1:54321/report", "https://evilfacebook.com/", "https://facebook.com.evil.example/", "about:blank"] {
      XCTAssertEqual(ObserpWebViewPolicy.popupTitle(for: URL(string: raw)), "obserp", raw)
    }
    XCTAssertEqual(ObserpWebViewPolicy.popupTitle(for: nil), "obserp")
  }

  // MARK: - Downloads

  func testDownloadsStartForAttachmentsAndUnrenderableTypes() {
    XCTAssertTrue(ObserpWebViewPolicy.shouldDownload(canShowMIMEType: false, contentDisposition: nil))
    XCTAssertTrue(ObserpWebViewPolicy.shouldDownload(canShowMIMEType: true, contentDisposition: "attachment; filename=\"a.csv\""))
    XCTAssertTrue(ObserpWebViewPolicy.shouldDownload(canShowMIMEType: true, contentDisposition: " Attachment"))
    XCTAssertFalse(ObserpWebViewPolicy.shouldDownload(canShowMIMEType: true, contentDisposition: "inline; filename=a.pdf"))
    XCTAssertFalse(ObserpWebViewPolicy.shouldDownload(canShowMIMEType: true, contentDisposition: nil))
  }

  func testDownloadsComeOnlyFromTrustedOrigins() {
    func download(_ raw: String, from source: String?) -> Bool {
      ObserpWebViewPolicy.allowsDownload(of: URL(string: raw)!, sourceOrigin: source.flatMap(URL.init(string:)), kernelBase: kernel)
    }
    XCTAssertTrue(download("http://127.0.0.1:54321/api/export.csv", from: nil))
    XCTAssertFalse(download("http://127.0.0.1:9999/api/export.csv", from: nil))
    XCTAssertFalse(download("https://evil.example/x.csv", from: "http://127.0.0.1:54321"))
    // blob:/data: carry no trustworthy origin of their own: the frame that made them must be trusted.
    XCTAssertTrue(download("blob:http://127.0.0.1:54321/3f0c", from: "http://127.0.0.1:54321"))
    XCTAssertTrue(download("data:text/csv,a%2Cb", from: "http://127.0.0.1:54321"))
    XCTAssertFalse(download("blob:http://127.0.0.1:54321/3f0c", from: nil))
    XCTAssertFalse(download("blob:https://evil.example/3f0c", from: "https://evil.example"))
    XCTAssertFalse(download("data:text/csv,a", from: "https://evil.example"))
  }

  func testDownloadFileNamesCannotEscapeTheirFolder() {
    XCTAssertEqual(ObserpWebViewPolicy.safeDownloadName("รายงาน.csv"), "รายงาน.csv")
    XCTAssertEqual(ObserpWebViewPolicy.safeDownloadName("../../Library/Preferences/x.plist"), "x.plist")
    XCTAssertEqual(ObserpWebViewPolicy.safeDownloadName("a:b.txt"), "a_b.txt")
    for bad in ["", " ", ".", "..", "/"] {
      XCTAssertEqual(ObserpWebViewPolicy.safeDownloadName(bad), "download", bad)
    }
  }
}
