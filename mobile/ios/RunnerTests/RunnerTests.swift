import UIKit
import WebKit
import XCTest
@testable import Runner

/// Hosted in the real app, so the `testLive…` cases drive the actual WKWebView and Go kernel.
/// The Runner scheme's Test action sets `OBSERP_MOBILE_LOCAL_ONLY=1` and `OBSERP_MOBILE_SEED_FIXTURE=1`: the
/// kernel then serves its own seeded in-memory fixture and the suite never reaches the shared server over Tailscale. Disable that
/// variable in the scheme to run the wired checks against a linked server on a real device.
final class RunnerTests: XCTestCase {
  private static let localOnlyKernel = ProcessInfo.processInfo.environment["OBSERP_MOBILE_LOCAL_ONLY"] == "1"

  func testKernelVersionMatchesDesktopRelease() throws {
    XCTAssertEqual(ObserpKernel.shared.version, "2.4.1")
  }

  func testRemoteOriginAllowlistEnforcesTailscalePorts() throws {
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "https://obserp-dev.example.ts.net:10000")!))
    XCTAssertTrue(allowsRemoteOrigin(URL(string: "https://obserp-dev.example.ts.net:3443")!))
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "https://obserp-dev.example.ts.net:3447")!))
    XCTAssertTrue(allowsRemoteOrigin(URL(string: "https://erp.example.ts.net")!))
    XCTAssertTrue(allowsRemoteOrigin(URL(string: "https://erp.example.ts.net:443")!))
    XCTAssertTrue(allowsRemoteOrigin(URL(string: "https://erp.example.ts.net:3443")!))
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "https://erp.example.ts.net:3447")!))
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "http://erp.example.ts.net")!))
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "https://erp.example.ts.net:8443")!))
    XCTAssertFalse(allowsRemoteOrigin(URL(string: "https://example.com")!))
  }

  func testOAuthPopupURLAllowlist() throws {
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "https://www.facebook.com/v24.0/dialog/oauth")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "https://m.facebook.com/login.php")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "https://fb.com/login")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "https://www.instagram.com/oauth/authorize")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "https://obserp-dev.example.ts.net:3443/oauth/meta/callback")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "http://127.0.0.1:54321/oauth/meta/callback")!))
    XCTAssertTrue(allowsOAuthPopupURL(URL(string: "http://localhost:3200/oauth/meta/callback")!))
    XCTAssertFalse(allowsOAuthPopupURL(URL(string: "https://example.com")!))
    XCTAssertFalse(allowsOAuthPopupURL(URL(string: "http://facebook.com")!))
    XCTAssertFalse(allowsOAuthPopupURL(URL(string: "https://evilfacebook.com")!))
    XCTAssertFalse(allowsOAuthPopupURL(URL(string: "https://erp.example.ts.net:8443")!))
  }

  func testEmbeddedKernelStartsOnLoopback() throws {
    let entryURL = try ObserpKernel.shared.startEntryURL()
    XCTAssertEqual(entryURL.scheme, "http")
    XCTAssertEqual(entryURL.host, "127.0.0.1")
    XCTAssertNotNil(ObserpKernel.shared.baseURL)
    XCTAssertTrue(ObserpKernel.shared.allowsNavigation(to: entryURL))
  }

  func testThemePreferenceMapsToInterfaceStyle() throws {
    XCTAssertEqual(ObserpThemeStore.interfaceStyle(for: "dark"), .dark)
    XCTAssertEqual(ObserpThemeStore.interfaceStyle(for: "light"), .light)
    // Not chosen: the shell defaults to dark even on a light-mode phone.
    XCTAssertEqual(ObserpThemeStore.interfaceStyle(for: "system"), .dark)
    XCTAssertEqual(ObserpThemeStore.interfaceStyle(for: nil), .dark)
    XCTAssertEqual(ObserpThemeStore.interfaceStyle(for: "other"), .dark)
  }

  func testZoomLockPolicyEnforcesNonScalableViewport() throws {
    XCTAssertTrue(ObserpWebViewPolicy.viewportContent.contains("maximum-scale=1.0"))
    XCTAssertTrue(ObserpWebViewPolicy.viewportContent.contains("user-scalable=no"))
    XCTAssertTrue(ObserpWebViewPolicy.zoomLockScriptSource.contains("gesturestart"))
    XCTAssertFalse(ObserpWebViewPolicy.zoomLockScriptSource.contains("touchmove"))
  }

  func testKeyboardGuideScriptPolicyMarksDocumentAndWindow() throws {
    XCTAssertTrue(ObserpWebViewPolicy.keyboardGuideScriptSource.contains("__obserpNativeKbGuide = true"))
    XCTAssertTrue(ObserpWebViewPolicy.keyboardGuideScriptSource.contains("dataset.iosKbGuide = '1'"))
  }

  @MainActor
  private var activeKeyWindow: UIWindow? {
    let windows = UIApplication.shared.connectedScenes
      .compactMap { $0 as? UIWindowScene }
      .flatMap { $0.windows }
    return windows.first { $0.isKeyWindow } ?? windows.first
  }

  @MainActor
  private func evalJSON(_ body: String, on webView: WKWebView) async throws -> [String: Any]? {
    let raw = try await webView.callAsyncJavaScript(body, arguments: [:], in: nil, contentWorld: .page)
    guard let jsonString = raw as? String,
      let data = jsonString.data(using: .utf8),
      let dict = try JSONSerialization.jsonObject(with: data) as? [String: Any]
    else {
      return nil
    }
    return dict
  }

  @MainActor
  private func runJS(_ body: String, on webView: WKWebView) async throws -> [String: Any] {
    guard let dict = try await evalJSON(body, on: webView) else {
      XCTFail("Expected JSON object string from WKWebView JS")
      return [:]
    }
    return dict
  }

  @MainActor
  private func waitForLiveWebView(timeoutSeconds: TimeInterval = 25.0) async throws -> (ObserpWebViewController, WKWebView, Bool) {
    let deadline = Date().addingTimeInterval(timeoutSeconds)
    while Date() < deadline {
      if let vc = activeKeyWindow?.rootViewController as? ObserpWebViewController,
        let wv = vc.activeWebView,
        wv.url != nil,
        !wv.isLoading
      {
        if let probe = try? await evalJSON(
          """
          if (document.readyState !== 'complete') return JSON.stringify({ settled: false });
          const root = document.querySelector('#root');
          if (!root || root.childElementCount === 0) return JSON.stringify({ settled: false });
          if (document.querySelector('.cl-auth-card')) {
            return JSON.stringify({ settled: true, authenticated: false });
          }
          const res = await fetch('/api/auth/session', { credentials: 'same-origin' });
          const data = res.ok ? await res.json() : null;
          if (data && data.authenticated && document.querySelector('.cl-shell')) {
            return JSON.stringify({ settled: true, authenticated: true });
          }
          return JSON.stringify({ settled: false });
          """,
          on: wv
        ), (probe["settled"] as? Bool) == true {
          let isAuthed = (probe["authenticated"] as? Bool) ?? false
          return (vc, wv, isAuthed)
        }
      }
      try await Task.sleep(nanoseconds: 250_000_000)
    }
    XCTFail("Timed out waiting for AuthGate or mobile shell in live WKWebView")
    throw CancellationError()
  }

  @MainActor
  private func attachWindowScreenshot(named name: String) {
    guard let win = activeKeyWindow else { return }
    let renderer = UIGraphicsImageRenderer(bounds: win.bounds)
    let image = renderer.image { _ in
      win.drawHierarchy(in: win.bounds, afterScreenUpdates: true)
    }
    let attachment = XCTAttachment(image: image)
    attachment.name = name
    attachment.lifetime = .keepAlways
    add(attachment)
  }

  @MainActor
  func testLiveWebViewLocksPinchAndDoubleTapZoomOnDevice() async throws {
    let (_, wv, _) = try await waitForLiveWebView()
    let sv = wv.scrollView

    XCTAssertEqual(sv.minimumZoomScale, 1.0, accuracy: 0.001)
    XCTAssertEqual(sv.maximumZoomScale, 1.0, accuracy: 0.001)
    XCTAssertFalse(sv.bouncesZoom)
    XCTAssertEqual(sv.zoomScale, 1.0, accuracy: 0.001)
    if let pinch = sv.pinchGestureRecognizer {
      XCTAssertFalse(pinch.isEnabled, "Pinch gesture recognizer must remain disabled")
    }
    XCTAssertNil(sv.delegate?.viewForZooming?(in: sv))

    let check = try await runJS(
      """
      const vp = document.querySelector('meta[name="viewport"]')?.getAttribute('content') || '';
      const ev = new Event('gesturestart', { cancelable: true });
      document.dispatchEvent(ev);
      const badFonts = [];
      for (const el of document.querySelectorAll('input:not([type="checkbox"]):not([type="radio"]), textarea, select')) {
        if (el.getClientRects().length === 0) continue;
        const fs = parseFloat(getComputedStyle(el).fontSize || '0');
        if (fs < 16) badFonts.push({ tag: el.tagName, name: el.getAttribute('name') || '', fs });
      }
      const focusable = Array.from(document.querySelectorAll('input:not([type="checkbox"]):not([type="radio"]), textarea'))
        .find((el) => el.getClientRects().length > 0 && !el.disabled);
      if (focusable) focusable.focus();
      return JSON.stringify({
        vp,
        zoomLocked: Boolean(window.__obserpZoomLocked),
        hasNativeClass: document.documentElement.classList.contains('is-native-mobile'),
        gesturePrevented: ev.defaultPrevented,
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
        badFonts,
        focused: Boolean(focusable)
      });
      """,
      on: wv
    )

    let vp = (check["vp"] as? String) ?? ""
    XCTAssertTrue(vp.contains("maximum-scale=1.0"), "Viewport missing maximum-scale=1.0: \(vp)")
    XCTAssertTrue(vp.contains("minimum-scale=1.0"), "Viewport missing minimum-scale=1.0: \(vp)")
    XCTAssertTrue(vp.contains("user-scalable=no"), "Viewport missing user-scalable=no: \(vp)")
    XCTAssertEqual(check["zoomLocked"] as? Bool, true)
    XCTAssertEqual(check["hasNativeClass"] as? Bool, true)
    XCTAssertEqual(check["gesturePrevented"] as? Bool, true)

    let scrollW = (check["scrollWidth"] as? Double) ?? 0
    let innerW = (check["innerWidth"] as? Double) ?? 0
    XCTAssertLessThanOrEqual(scrollW, innerW + 1.0, "Unexpected horizontal overflow: \(scrollW) vs \(innerW)")

    let badFonts = (check["badFonts"] as? [[String: Any]]) ?? []
    XCTAssertTrue(badFonts.isEmpty, "Visible inputs below 16px allow iOS focus zoom: \(badFonts)")

    if (check["focused"] as? Bool) == true {
      try await Task.sleep(nanoseconds: 350_000_000)
      XCTAssertEqual(wv.scrollView.zoomScale, 1.0, accuracy: 0.001, "Focusing input zoomed WebView")
      _ = try await runJS("document.activeElement && document.activeElement.blur && document.activeElement.blur(); return '{}';", on: wv)
      try await Task.sleep(nanoseconds: 150_000_000)
    }
  }

  @MainActor
  private func openVisibleChat(_ wv: WKWebView) async throws {
    let result = try await runJS("""
      const click = selector => document.querySelector(selector)?.click();
      const end = Date.now() + 8000;
      while (Date.now() < end) {
        click('[data-testid="branch-card-all"]');
        if (document.querySelector('.cl-ai-composer')?.getBoundingClientRect().height > 0) break;
        if (location.pathname !== '/ai') click('[data-testid="exec-ai-agent-link"],[data-testid="ask-ai-trigger"]');
        else click('[data-testid="mobile-bot-hub"] .cl-bot-row-main,[data-testid="hub-new-chat"]');
        await new Promise(resolve => setTimeout(resolve, 150));
      }
      return JSON.stringify({ visible: document.querySelector('.cl-ai-composer')?.getBoundingClientRect().height > 0 });
      """, on: wv)
    XCTAssertEqual(result["visible"] as? Bool, true)
  }

  @MainActor
  func testLiveMobileExecutiveChatAndDataFactoryOnDevice() async throws {
    let (_, wv, authenticated) = try await waitForLiveWebView()

    guard authenticated else {
      let authCheck = try await runJS(
        """
        const card = document.querySelector('.cl-auth-card');
        const email = document.querySelector('#auth-email');
        return JSON.stringify({
          hasAuthCard: Boolean(card),
          emailFont: email ? getComputedStyle(email).fontSize : '',
          overflowX: document.documentElement.scrollWidth > window.innerWidth + 1
        });
        """,
        on: wv
      )
      XCTAssertEqual(authCheck["hasAuthCard"] as? Bool, true)
      XCTAssertEqual(authCheck["emailFont"] as? String, "16px")
      XCTAssertEqual(authCheck["overflowX"] as? Bool, false)
      attachWindowScreenshot(named: "wired-auth-gate")
      XCTContext.runActivity(named: "AUTH_STATE=unauthenticated (verified live auth gate on device)") { _ in }
      return
    }

    try await openVisibleChat(wv)
    let chatCheck = try await runJS(
      """
      const waitFor = async (sel, ms = 6000) => {
        const end = Date.now() + ms;
        while (Date.now() < end) {
          const el = document.querySelector(sel);
          if (el) return el;
          await new Promise((r) => setTimeout(r, 150));
        }
        return null;
      };
      const aiRoot = await waitFor('[data-testid="ai-chat"]');
      const more = document.querySelector('[data-testid="chat-more-menu"]');
      more?.click();
      const newChatBtn = await waitFor('[data-testid="more-new-chat"],[data-testid="ai-new-thread"],[data-testid="kb-new-chat"]');
      if (more) more.click();
      const composer = document.querySelector('.cl-ai-composer');
      const input = document.querySelector('[data-testid="kb-input"]');
      const msgAi = document.querySelector('.cl-ai-msg.is-assistant');
      const composerRect = composer ? composer.getBoundingClientRect() : null;
      if (input) input.focus();
      return JSON.stringify({
        hasShell: Boolean(document.querySelector('.cl-shell')),
        hasAiRoot: Boolean(aiRoot),
        hasNewChatBtn: Boolean(newChatBtn),
        composerBottom: composerRect ? composerRect.bottom : -1,
        innerHeight: window.innerHeight,
        inputFont: input ? getComputedStyle(input).fontSize : '',
        bubbleBg: msgAi ? getComputedStyle(msgAi).backgroundColor : '',
        bubbleRadius: msgAi ? getComputedStyle(msgAi).borderTopLeftRadius : '',
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1
      });
      """,
      on: wv
    )
    XCTAssertEqual(chatCheck["hasShell"] as? Bool, true)
    XCTAssertEqual(chatCheck["hasAiRoot"] as? Bool, true)
    XCTAssertEqual(chatCheck["hasNewChatBtn"] as? Bool, true, "The chat keeps one thread; แชทใหม่ is its thread control")
    XCTAssertEqual(chatCheck["inputFont"] as? String, "16px")
    XCTAssertEqual(chatCheck["overflowX"] as? Bool, false)
    let composerBottom = (chatCheck["composerBottom"] as? Double) ?? -1
    let innerHeight = (chatCheck["innerHeight"] as? Double) ?? 0
    XCTAssertGreaterThan(composerBottom, 0)
    XCTAssertLessThanOrEqual(composerBottom, innerHeight + 1.0)
    if let bubbleBg = chatCheck["bubbleBg"] as? String, !bubbleBg.isEmpty {
      XCTAssertNotEqual(bubbleBg, "rgba(0, 0, 0, 0)")
    }
    try await Task.sleep(nanoseconds: 350_000_000)
    XCTAssertEqual(wv.scrollView.zoomScale, 1.0, accuracy: 0.001)
    _ = try await runJS("document.activeElement && document.activeElement.blur && document.activeElement.blur(); return '{}';", on: wv)
    attachWindowScreenshot(named: "wired-assistant")

    if Self.localOnlyKernel {
      // The Data Factory store lives on the shared server; the local-only kernel has none to show, so only the way there is checked.
      let dfPath = try await runJS(
        "\(Self.clickLinkJS("/data-factory")) const end = Date.now() + 4000; while (location.pathname !== '/data-factory' && Date.now() < end) await new Promise((r) => setTimeout(r, 150)); return JSON.stringify({ path: location.pathname });",
        on: wv
      )
      XCTAssertEqual(dfPath["path"] as? String, "/data-factory")
      XCTContext.runActivity(named: "Data Factory tabs skipped (local-only kernel)") { _ in }
    } else {
      try await verifyDataFactoryTabs(on: wv)
    }
    attachWindowScreenshot(named: "from-data-factory")
    try await verifyRemoteDeck(on: wv)
  }

  /// JS that clicks the page's link to `href`. The phone's 3D shell has no sidebar, so it opens the full menu from search first.
  private static func clickLinkJS(_ href: String) -> String {
    """
    const waitSel = async (sel, ms = 6000) => {
      const end = Date.now() + ms;
      while (Date.now() < end) {
        const el = document.querySelector(sel);
        if (el) return el;
        await new Promise((r) => setTimeout(r, 150));
      }
      return null;
    };
    const target = 'a:not([inert] a)[href="\(href)"]';
    if (!document.querySelector(target)) {
      const menu = await waitSel('[data-testid="search-trigger"],[data-testid="mobile-menu-toggle"]');
      menu?.click();
      if (menu?.matches('[data-testid="mobile-menu-toggle"]')) {
        (await waitSel('.is-mobile-open [data-testid="drawer-search"]'))?.click();
      }
      (await waitSel('[data-testid="search-menu-link"]'))?.click();
    }
    const link = await waitSel(target);
    link?.closest('details:not([open])')?.querySelector('summary')?.click();
    link?.click();
    """
  }

  @MainActor
  private func verifyDataFactoryTabs(on wv: WKWebView) async throws {
    let dfNav = try await runJS(
      """
      \(Self.clickLinkJS("/data-factory"))
      const end = Date.now() + 8000;
      let tabs = null;
      while (Date.now() < end) {
        tabs = document.querySelector('[data-testid="df-tabs"]');
        if (tabs) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      const finderBtns = Array.from(document.querySelectorAll('button')).filter((b) =>
        (b.textContent || '').includes('Reveal in Finder') || (b.textContent || '').includes('เปิดใน Finder')
      ).length;
      const openPipeline = Boolean(document.querySelector('[data-testid="df-open-pipeline-btn"]'));
      const openAdvisor = Boolean(document.querySelector('[data-testid="df-open-advisor-btn"]'));
      const pipeTabBtn = document.querySelector('[data-testid="df-tab-pipeline"]');
      if (pipeTabBtn) pipeTabBtn.click();
      let pipeRoot = null;
      const endPipe = Date.now() + 5000;
      while (Date.now() < endPipe) {
        pipeRoot = document.querySelector('[data-testid="df-pipeline-tab"]');
        if (pipeRoot) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      const pipeOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
      return JSON.stringify({
        hasTabs: Boolean(tabs),
        finderBtns,
        openPipeline,
        openAdvisor,
        hasPipeTab: Boolean(pipeRoot),
        pipeOverflow
      });
      """,
      on: wv
    )
    XCTAssertEqual(dfNav["hasTabs"] as? Bool, true)
    XCTAssertEqual(dfNav["finderBtns"] as? Int, 0)
    XCTAssertEqual(dfNav["openPipeline"] as? Bool, false)
    XCTAssertEqual(dfNav["openAdvisor"] as? Bool, false)
    XCTAssertEqual(dfNav["hasPipeTab"] as? Bool, true)
    XCTAssertEqual(dfNav["pipeOverflow"] as? Bool, false)
    attachWindowScreenshot(named: "wired-df-pipeline")

    let advCheck = try await runJS(
      """
      const advTabBtn = document.querySelector('[data-testid="df-tab-advisor"]');
      if (advTabBtn) advTabBtn.click();
      const end = Date.now() + 5000;
      let advRoot = null;
      while (Date.now() < end) {
        advRoot = document.querySelector('[data-testid="df-advisor-tab"]');
        if (advRoot) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      const advOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
      return JSON.stringify({ hasAdvTab: Boolean(advRoot), advOverflow });
      """,
      on: wv
    )
    XCTAssertEqual(advCheck["hasAdvTab"] as? Bool, true)
    XCTAssertEqual(advCheck["advOverflow"] as? Bool, false)
    attachWindowScreenshot(named: "wired-df-advisor")

    let rolesCheck = try await runJS(
      """
      const openRoles = Boolean(document.querySelector('[data-testid="df-open-roles-btn"]'));
      const rolesTabBtn = document.querySelector('[data-testid="df-tab-roles"]');
      if (rolesTabBtn) rolesTabBtn.click();
      const end = Date.now() + 5000;
      let rolesRoot = null;
      while (Date.now() < end) {
        rolesRoot = document.querySelector('[data-testid="df-roles-tab"]');
        if (rolesRoot) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      const rolesOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
      return JSON.stringify({ openRoles, hasRolesTab: Boolean(rolesRoot), rolesOverflow });
      """,
      on: wv
    )
    XCTAssertEqual(rolesCheck["openRoles"] as? Bool, false)
    XCTAssertEqual(rolesCheck["hasRolesTab"] as? Bool, true)
    XCTAssertEqual(rolesCheck["rolesOverflow"] as? Bool, false)
    attachWindowScreenshot(named: "wired-df-roles")
  }

  @MainActor
  private func verifyRemoteDeck(on wv: WKWebView) async throws {
    let remoteCheck = try await runJS(
      """
      \(Self.clickLinkJS("/remote"))
      const end = Date.now() + 8000;
      let deck = null;
      while (Date.now() < end) {
        deck = document.querySelector('[data-testid="remote-control-deck"]');
        if (deck) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      let imgLoaded = false;
      const imgEnd = Date.now() + 6000;
      while (Date.now() < imgEnd) {
        const img = document.querySelector('[data-testid="remote-screen-img"]');
        if (document.querySelector('[data-testid="remote-unsupported"]')) break;
        if (img && img.naturalWidth > 0) {
          imgLoaded = true;
          break;
        }
        await new Promise((r) => setTimeout(r, 150));
      }
      const toggle = document.querySelector('[data-testid="remote-takeover-toggle"]');
      const input = document.querySelector('[data-testid="remote-type-input"]');
      if (input) input.focus();
      return JSON.stringify({
        route: location.pathname,
        hasDeck: Boolean(deck),
        unsupported: Boolean(document.querySelector('[data-testid="remote-unsupported"]')?.getBoundingClientRect().height),
        toggleDisabled: toggle?.disabled,
        hasInput: Boolean(input),
        hasImage: Boolean(document.querySelector('[data-testid="remote-screen-img"]')),
        observeDefault: toggle?.getAttribute('aria-pressed') === 'false',
        inputFont: input ? getComputedStyle(input).fontSize : '',
        imgLoaded,
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1
      });
      """,
      on: wv
    )
    XCTAssertEqual(remoteCheck["route"] as? String, "/remote")
    XCTAssertEqual(remoteCheck["hasDeck"] as? Bool, true)
    XCTAssertEqual(remoteCheck["observeDefault"] as? Bool, true)
    if Self.localOnlyKernel {
      // An embedded iPhone kernel cannot stream a desktop or accept input.
      XCTAssertEqual(remoteCheck["unsupported"] as? Bool, true)
      XCTAssertEqual(remoteCheck["toggleDisabled"] as? Bool, true)
      XCTAssertEqual(remoteCheck["hasInput"] as? Bool, false)
      XCTAssertEqual(remoteCheck["hasImage"] as? Bool, false)
    } else {
      XCTAssertEqual(remoteCheck["inputFont"] as? String, "16px")
      XCTAssertEqual(remoteCheck["imgLoaded"] as? Bool, true)
    }
    XCTAssertEqual(remoteCheck["overflowX"] as? Bool, false)
    try await Task.sleep(nanoseconds: 350_000_000)
    XCTAssertEqual(wv.scrollView.zoomScale, 1.0, accuracy: 0.001)
    _ = try await runJS("document.activeElement && document.activeElement.blur && document.activeElement.blur(); return '{}';", on: wv)
    attachWindowScreenshot(named: "wired-remote")
    if Self.localOnlyKernel {
      wv.reload()
      let (_, reloaded, signedIn) = try await waitForLiveWebView()
      XCTAssertTrue(signedIn)
      let direct = try await runJS("""
        const end = Date.now() + 6000;
        while (!document.querySelector('[data-testid="remote-unsupported"]') && Date.now() < end)
          await new Promise(r => setTimeout(r, 150));
        return JSON.stringify({ path: location.pathname, unsupported: !!document.querySelector('[data-testid="remote-unsupported"]') });
        """, on: reloaded)
      XCTAssertEqual(direct["path"] as? String, "/remote")
      XCTAssertEqual(direct["unsupported"] as? Bool, true)
      attachWindowScreenshot(named: "remote-direct")
    }

    _ = try await runJS("(document.querySelector('[data-testid=\"exec-ai-agent-link\"]') || document.querySelector('[data-testid=\"ask-ai-trigger\"]'))?.click(); return '{}';", on: wv)
    XCTContext.runActivity(named: "AUTH_STATE=authenticated (verified Assistant + DataFactory + Remote on device)") { _ in }
  }

  // MARK: - Native shell contracts on the live WebView

  @MainActor
  private func waitUntil(_ what: String, timeout: TimeInterval = 15, _ condition: () -> Bool) async throws {
    let deadline = Date().addingTimeInterval(timeout)
    while !condition() {
      guard Date() < deadline else {
        XCTFail("Timed out waiting until \(what)")
        throw CancellationError()
      }
      try await Task.sleep(nanoseconds: 100_000_000)
    }
  }

  /// Runs `trigger` (a reload or kernel restart), then waits for the SPA to settle on a new document.
  @MainActor
  private func settleFreshDocument(on wv: WKWebView, after trigger: () -> Void) async throws {
    _ = try await runJS("window.__obserpTestStale = true; return '{}';", on: wv)
    trigger()
    let deadline = Date().addingTimeInterval(25)
    while Date() < deadline {
      if !wv.isLoading,
        let probe = try? await evalJSON("return JSON.stringify({ stale: Boolean(window.__obserpTestStale) });", on: wv),
        (probe["stale"] as? Bool) == false
      {
        _ = try await waitForLiveWebView()
        return
      }
      try await Task.sleep(nanoseconds: 200_000_000)
    }
    XCTFail("Timed out waiting for a fresh document")
    throw CancellationError()
  }

  @MainActor
  func testLiveBridgeAnswersOnlyTheTopLevelDocument() async throws {
    let (_, wv, _) = try await waitForLiveWebView()
    let result = try await runJS(
      """
      const replies = {};
      const previous = window.__obserpNativeReply;
      window.__obserpNativeReply = (id, payload) => { replies[id] = payload; };
      const frame = document.createElement('iframe');
      document.body.appendChild(frame);
      try {
        const frameBridge = frame.contentWindow.webkit?.messageHandlers?.obserpNative;
        // Posted first: replies keep order, so a leaked sub-frame reply would land before the top one.
        if (frameBridge) frameBridge.postMessage({ action: 'version', id: 'frame' });
        window.webkit.messageHandlers.obserpNative.postMessage({ action: 'version', id: 'top' });
        const end = Date.now() + 5000;
        while (!replies.top && Date.now() < end) await new Promise((r) => setTimeout(r, 50));
        await new Promise((r) => setTimeout(r, 300));
        return JSON.stringify({ top: replies.top || null, frame: replies.frame || null, frameHasBridge: Boolean(frameBridge) });
      } finally {
        frame.remove();
        window.__obserpNativeReply = previous;
      }
      """,
      on: wv
    )

    let top = try XCTUnwrap(result["top"] as? [String: Any], "The top-level document got no bridge reply")
    XCTAssertEqual(top["ok"] as? Bool, true)
    XCTAssertEqual(top["version"] as? String, "2.4.1")
    XCTAssertEqual(top["formFactor"] as? String, UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "ios")
    XCTAssertEqual(result["frameHasBridge"] as? Bool, true, "Sub-frame check is vacuous without a bridge object")
    XCTAssertTrue(result["frame"] is NSNull, "A sub-frame drove the native bridge")
  }

  @MainActor
  func testLiveOAuthPopupOpensWithoutBridgeAccess() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    let result = try await runJS(
      """
      const replies = {};
      const previous = window.__obserpNativeReply;
      window.__obserpNativeReply = (id, payload) => { replies[id] = payload; };
      // Same call shape as the CRM inbox's Meta login.
      const popup = window.open('about:blank', '_blank', 'popup,width=540,height=700');
      window.__obserpTestPopup = popup;
      try {
        const popupBridge = popup?.webkit?.messageHandlers?.obserpNative;
        if (popupBridge) popupBridge.postMessage({ action: 'version', id: 'popup' });
        window.webkit.messageHandlers.obserpNative.postMessage({ action: 'version', id: 'top' });
        const end = Date.now() + 5000;
        while (!replies.top && Date.now() < end) await new Promise((r) => setTimeout(r, 50));
        await new Promise((r) => setTimeout(r, 300));
        return JSON.stringify({
          opened: Boolean(popup),
          popupHasBridge: Boolean(popupBridge),
          popupReply: replies.popup || null,
          topReplied: Boolean(replies.top)
        });
      } finally {
        window.__obserpNativeReply = previous;
      }
      """,
      on: wv
    )
    addTeardownBlock { @MainActor in
      if vc.presentedViewController != nil { vc.dismiss(animated: false) }
    }
    XCTAssertEqual(result["opened"] as? Bool, true, "window.open must still reach the popup sheet")
    XCTAssertTrue(vc.presentedViewController is UINavigationController)
    XCTAssertEqual(result["topReplied"] as? Bool, true)
    XCTAssertEqual(result["popupHasBridge"] as? Bool, true, "Popup check is vacuous without a bridge object")
    XCTAssertTrue(result["popupReply"] is NSNull, "The popup drove the native bridge")

    // UIKit drops a dismiss issued while the sheet is still animating in.
    try await waitUntil("the popup sheet finishes presenting", timeout: 5) { vc.presentedViewController?.isBeingPresented == false }
    _ = try await runJS("window.__obserpTestPopup?.close(); delete window.__obserpTestPopup; return '{}';", on: wv)
    try await waitUntil("window.close() dismisses the popup sheet", timeout: 5) { vc.presentedViewController == nil }
  }

  @MainActor
  func testLiveSafeAreaInsetsReachTheFullBleedWebView() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()

    XCTAssertEqual(wv.frame, vc.view.bounds, "The WebView must run edge to edge so the SPA paints under the status bar")
    XCTAssertEqual(wv.scrollView.contentInsetAdjustmentBehavior, .never)
    XCTAssertEqual(wv.scrollView.adjustedContentInset, .zero, "UIKit insets on top of env(safe-area-inset-*) would double the padding")
    let native = wv.safeAreaInsets
    XCTAssertGreaterThan(native.top, 0, "Expected a status bar or Dynamic Island inset")

    let css = try await runJS(
      """
      const probe = document.createElement('div');
      probe.style.position = 'fixed';
      probe.style.visibility = 'hidden';
      for (const edge of ['Top', 'Right', 'Bottom', 'Left']) {
        probe.style['padding' + edge] = 'env(safe-area-inset-' + edge.toLowerCase() + ')';
      }
      document.body.appendChild(probe);
      const cs = getComputedStyle(probe);
      const out = {
        top: parseFloat(cs.paddingTop),
        right: parseFloat(cs.paddingRight),
        bottom: parseFloat(cs.paddingBottom),
        left: parseFloat(cs.paddingLeft),
        innerHeight: window.innerHeight
      };
      probe.remove();
      return JSON.stringify(out);
      """,
      on: wv
    )
    for (edge, expected) in [("top", native.top), ("right", native.right), ("bottom", native.bottom), ("left", native.left)] {
      XCTAssertEqual((css[edge] as? Double) ?? -1, Double(expected), accuracy: 1.0, "env(safe-area-inset-\(edge))")
    }
    XCTAssertEqual((css["innerHeight"] as? Double) ?? 0, Double(wv.bounds.height), accuracy: 1.0)
  }

  @MainActor
  func testLiveWebViewLocksOuterScrollAndKeyboardGuide() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    let sv = wv.scrollView

    XCTAssertFalse(sv.bounces)
    XCTAssertFalse(sv.alwaysBounceVertical)
    XCTAssertFalse(sv.alwaysBounceHorizontal)
    XCTAssertFalse(sv.showsVerticalScrollIndicator)
    XCTAssertFalse(sv.showsHorizontalScrollIndicator)
    XCTAssertEqual(sv.contentInsetAdjustmentBehavior, .never)

    // WebKit can report scrolling disabled when the document fits the viewport.
    // Give the live page scroll range before checking the native setting and clamp.
    let original = try await runJS(
      """
      const style = document.documentElement.style;
      const saved = style.cssText;
      style.setProperty('position', 'static', 'important');
      style.setProperty('overflow-y', 'auto', 'important');
      style.setProperty('min-height', '200vh', 'important');
      return JSON.stringify({ saved });
      """,
      on: wv
    )
    addTeardownBlock { @MainActor in
      _ = try await wv.callAsyncJavaScript("document.documentElement.style.cssText = saved;",
        arguments: original, in: nil, contentWorld: .page)
    }
    try await waitUntil("the main frame has scroll range", timeout: 3) { sv.contentSize.height > sv.bounds.height }
    XCTAssertTrue(sv.isScrollEnabled)

    // Bottom edge must be pinned to keyboardLayoutGuide.topAnchor so the keyboard resizes the frame cleanly.
    if #available(iOS 15.0, *) {
      XCTAssertTrue(vc.view.keyboardLayoutGuide.followsUndockedKeyboard)
      if #available(iOS 17.0, *) {
        XCTAssertFalse(vc.view.keyboardLayoutGuide.usesBottomSafeArea)
      }
      let hasKeyboardBottomConstraint = vc.view.constraints.contains { c in
        c.isActive
          && ((c.firstItem === wv && c.firstAttribute == .bottom
            && c.secondItem === vc.view.keyboardLayoutGuide && c.secondAttribute == .top)
            || (c.secondItem === wv && c.secondAttribute == .bottom
              && c.firstItem === vc.view.keyboardLayoutGuide && c.firstAttribute == .top))
      }
      XCTAssertTrue(hasKeyboardBottomConstraint, "WKWebView bottomAnchor must be pinned to view.keyboardLayoutGuide.topAnchor")
    }

    XCTAssertTrue(sv.delegate === vc)
    let offset = CGPoint(x: 1, y: 340)
    sv.contentOffset = offset
    XCTAssertEqual(sv.contentOffset, .zero, "The scroll delegate must immediately clamp the outer offset")

    // Simulate focus scrolling before WebKit delivers the outer delegate callback.
    sv.delegate = nil
    sv.contentOffset = offset
    let inner = UIScrollView()
    inner.contentOffset = offset
    vc.scrollViewDidScroll(inner)
    XCTAssertEqual(inner.contentOffset, offset)
    XCTAssertEqual(sv.contentOffset, offset)
    vc.viewDidLayoutSubviews()
    sv.delegate = vc
    XCTAssertEqual(sv.contentOffset, .zero, "Layout must clamp even without a scroll callback")

    // Native keyboard-guide marker must be injected at document start.
    let domCheck = try await runJS(
      """
      return JSON.stringify({
        nativeKbGuide: window.__obserpNativeKbGuide === true,
        datasetKbGuide: document.documentElement.dataset.iosKbGuide || ''
      });
      """,
      on: wv
    )
    XCTAssertEqual(domCheck["nativeKbGuide"] as? Bool, true)
    XCTAssertEqual(domCheck["datasetKbGuide"] as? String, "1")
    XCTAssertEqual(sv.contentOffset, .zero)
  }

  @MainActor
  func testWebViewControllerReleasesKeyboardObserver() async throws {
    weak var observer: ObserpWebViewController?
    autoreleasepool {
      let vc = ObserpWebViewController()
      vc.loadViewIfNeeded()
      observer = vc
    }
    try await waitUntil("the web view releases its keyboard observer", timeout: 3) { observer == nil }
  }

  @MainActor
  func testWebViewsHandTouchesStraightToThePage() throws {
    func assertOneTapScrollView(_ wv: WKWebView, _ name: String) {
      let sv = wv.scrollView
      XCTAssertFalse(sv.delaysContentTouches, "\(name): taps must not wait for the pan recognizer")
      XCTAssertTrue(sv.canCancelContentTouches, name)
      XCTAssertFalse(sv.scrollsToTop, "\(name): the clamped outer view must not steal status-bar taps")
      XCTAssertTrue(sv.isScrollEnabled, "\(name): WebKit hands pans to nested overflow through this recognizer")
      XCTAssertTrue(wv.isOpaque, name)
    }
    let vc = ObserpWebViewController()
    vc.loadViewIfNeeded()
    assertOneTapScrollView(try XCTUnwrap(vc.activeWebView), "shell")
    let popup = ObserpOAuthPopupViewController(configuration: WKWebViewConfiguration())
    popup.loadViewIfNeeded()
    assertOneTapScrollView(popup.webView, "popup")
  }

  func testWebViewsAnswerJavaScriptDialogsAndDownloads() {
    let confirm = #selector(WKUIDelegate.webView(_:runJavaScriptConfirmPanelWithMessage:initiatedByFrame:completionHandler:))
    let alert = #selector(WKUIDelegate.webView(_:runJavaScriptAlertPanelWithMessage:initiatedByFrame:completionHandler:))
    for type in [ObserpWebViewController.self, ObserpOAuthPopupViewController.self] as [UIViewController.Type] {
      XCTAssertTrue(type.instancesRespond(to: confirm), "\(type)")
      XCTAssertTrue(type.instancesRespond(to: alert), "\(type)")
    }
    XCTAssertTrue(ObserpWebViewController.conforms(to: WKDownloadDelegate.self))
    for name in [
      "webView:decidePolicyForNavigationResponse:decisionHandler:",
      "webView:navigationAction:didBecomeDownload:",
      "webView:navigationResponse:didBecomeDownload:",
      "webViewWebContentProcessDidTerminate:",
    ] {
      XCTAssertTrue(ObserpWebViewController.instancesRespond(to: NSSelectorFromString(name)), name)
    }
  }

  @MainActor
  func testLiveConfirmUsesANativeAlertAndCompletesOnce() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    // Fire and forget: confirm() blocks the page, so awaiting this script would deadlock the test.
    wv.evaluateJavaScript("window.__obserpConfirmed = confirm('Delete draft?'); void 0;") { _, _ in }
    var shown: UIAlertController?
    try await waitUntil("the native confirm shows") {
      shown = vc.presentedViewController as? UIAlertController
      return shown != nil
    }
    let alert = try XCTUnwrap(shown)
    XCTAssertEqual(alert.message, "Delete draft?")
    XCTAssertEqual(alert.actions.count, 2)
    let ok = try XCTUnwrap(alert.actions.first { $0.style == .default })
    typealias Handler = @convention(block) (UIAlertAction) -> Void
    let handler = unsafeBitCast(try XCTUnwrap(ok.value(forKey: "handler") as AnyObject?), to: Handler.self)
    handler(ok)
    handler(ok)  // WebKit raises if a dialog's completion runs twice.
    alert.dismiss(animated: false)
    let result = try await runJS("return JSON.stringify({ confirmed: window.__obserpConfirmed });", on: wv)
    XCTAssertEqual(result["confirmed"] as? Bool, true)
  }

  @MainActor
  func testLiveZoomLockRunsBeforeThePageParses() async throws {
    let (_, wv, _) = try await waitForLiveWebView()
    let lock = wv.configuration.userContentController.userScripts.first { $0.source == ObserpWebViewPolicy.zoomLockScriptSource }
    XCTAssertEqual(try XCTUnwrap(lock).injectionTime, .atDocumentStart)
    let viewport = try await runJS(
      "return JSON.stringify({ content: document.querySelector('meta[name=\"viewport\"]')?.content || '' });", on: wv)
    XCTAssertTrue(((viewport["content"] as? String) ?? "").contains("interactive-widget=resizes-content"), "\(viewport)")
  }

  @MainActor
  func testLiveKeyboardNotificationsUpdateWebViewState() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    func assertKeyboardState(isOpen: Bool) async throws {
      let state = try await runJS(
        """
        const root = document.documentElement;
        return JSON.stringify({
          open: root.dataset.kbOpen ?? null,
          css: root.style.getPropertyValue('--kb-open')
        });
        """,
        on: wv
      )
      if isOpen {
        XCTAssertEqual(state["open"] as? String, "1")
      } else {
        XCTAssertTrue(state["open"] is NSNull)
      }
      XCTAssertEqual(state["css"] as? String, isOpen ? "1" : "0")
    }

    for isOpen in [true, false] {
      _ = try await wv.evaluateJavaScript(ObserpWebViewPolicy.keyboardOpenScript(isOpen: isOpen))
      try await assertKeyboardState(isOpen: isOpen)
    }

    let sv = wv.scrollView
    for isOpen in [true, false] {
      let name = isOpen ? UIResponder.keyboardWillShowNotification : UIResponder.keyboardWillHideNotification
      sv.delegate = nil
      sv.contentOffset = CGPoint(x: 0, y: 1)
      NotificationCenter.default.post(name: name, object: nil)
      sv.delegate = vc
      XCTAssertEqual(sv.contentOffset, .zero)
      try await assertKeyboardState(isOpen: isOpen)
    }
  }

  @MainActor
  func testLiveDarkModePreferenceDrivesNativeChrome() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    let window = try XCTUnwrap(vc.view.window)
    let original = ObserpThemeStore.currentPreference
    addTeardownBlock { @MainActor in
      window.overrideUserInterfaceStyle = ObserpThemeStore.save(original)
    }

    // The SPA owns the preference (localStorage `obserp:theme`) and reports it over the bridge on load.
    func applySpaTheme(_ preference: String) async throws {
      _ = try await runJS("localStorage.setItem('obserp:theme', '\(preference)'); return '{}';", on: wv)
      try await settleFreshDocument(on: wv) { wv.reload() }
      try await waitUntil("the native store holds \(preference)") { ObserpThemeStore.currentPreference == preference }
    }

    for (preference, style) in [("dark", UIUserInterfaceStyle.dark), ("light", .light)] {
      try await applySpaTheme(preference)
      XCTAssertEqual(window.overrideUserInterfaceStyle, style)
      try await waitUntil("the shell's traits turn \(preference)", timeout: 3) { vc.traitCollection.userInterfaceStyle == style }
      // Rubber-band and under-page areas follow the chosen theme, whatever the phone's own appearance.
      let stage = ObserpWebViewController.creamStageColor.resolvedColor(with: UITraitCollection(userInterfaceStyle: style))
      // WebKit hands back an equal colour in a different colour space object, so compare RGBA.
      func rgba(_ color: UIColor?) -> [CGFloat] {
        var (r, g, b, a): (CGFloat, CGFloat, CGFloat, CGFloat) = (0, 0, 0, 0)
        _ = color?.getRed(&r, green: &g, blue: &b, alpha: &a)
        return [r, g, b, a].map { ($0 * 255).rounded() }
      }
      for phone in [UIUserInterfaceStyle.light, .dark] {
        let phoneTraits = UITraitCollection(userInterfaceStyle: phone)
        XCTAssertEqual(rgba(wv.underPageBackgroundColor.resolvedColor(with: phoneTraits)), rgba(stage), "\(preference) on a \(phone.rawValue) phone")
        XCTAssertEqual(rgba(wv.backgroundColor?.resolvedColor(with: phoneTraits)), rgba(stage))
        XCTAssertEqual(rgba(wv.scrollView.backgroundColor?.resolvedColor(with: phoneTraits)), rgba(stage))
      }

      let wantsDark = preference == "dark"
      let web = try await runJS(
        """
        const mq = window.matchMedia('(prefers-color-scheme: dark)');
        const end = Date.now() + 3000;
        while (mq.matches !== \(wantsDark) && Date.now() < end) await new Promise((r) => setTimeout(r, 50));
        return JSON.stringify({ theme: document.documentElement.dataset.theme || '', prefersDark: mq.matches });
        """,
        on: wv
      )
      XCTAssertEqual(web["theme"] as? String, preference)
      XCTAssertEqual(web["prefersDark"] as? Bool, wantsDark, "The WebView must inherit the native appearance override")
      attachWindowScreenshot(named: "shell-theme-\(preference)")
    }

    try await applySpaTheme(original)
    XCTAssertEqual(window.overrideUserInterfaceStyle, ObserpThemeStore.interfaceStyle(for: original))
  }

  @MainActor
  func testLiveExecutiveComposerOffersImagePickerForVisionOcr() async throws {
    let (_, wv, authenticated) = try await waitForLiveWebView()
    try XCTSkipUnless(authenticated, "The executive composer only renders after sign-in")

    try await openVisibleChat(wv)
    let picker = try await runJS(
      """
      const end = Date.now() + 6000;
      let input = null;
      while (!input && Date.now() < end) {
        input = document.querySelector('.cl-ai-composer input[type="file"]');
        if (!input) await new Promise((r) => setTimeout(r, 150));
      }
      const plus = document.querySelector('[data-testid="composer-plus"]');
      const rect = plus ? plus.getBoundingClientRect() : null;
      return JSON.stringify({
        hasInput: Boolean(input),
        accept: input ? input.accept : '',
        capture: input ? input.hasAttribute('capture') : false,
        disabled: input ? input.disabled : true,
        plusVisible: Boolean(rect && rect.width > 0 && rect.height > 0),
        plusLabel: plus ? plus.getAttribute('aria-label') || '' : ''
      });
      """,
      on: wv
    )
    XCTAssertEqual(picker["hasInput"] as? Bool, true)
    let accept = (picker["accept"] as? String) ?? ""
    // WKWebView's own sheet (Photo Library / Take Photo / Choose File) is built from these types;
    // The shared composer accepts images with a wildcard or both explicit camera formats.
    XCTAssertTrue(accept.split(separator: ",").contains("image/*") || (accept.contains("image/jpeg") && accept.contains("image/png")), accept)
    XCTAssertEqual(picker["capture"] as? Bool, false, "A capture attribute would hide the photo library, and the Simulator has no camera")
    XCTAssertEqual(picker["disabled"] as? Bool, false)
    XCTAssertEqual(picker["plusVisible"] as? Bool, true)
    XCTAssertFalse(((picker["plusLabel"] as? String) ?? "").isEmpty, "The attach button needs an accessible name")
  }

  // MARK: - Session and saved records across reload and background

  private static let seededFixture = ProcessInfo.processInfo.environment["OBSERP_MOBILE_SEED_FIXTURE"] == "1"

  /// Logs the status of every fetch and XHR the SPA makes; sessionStorage carries the log across reloads.
  private static let statusRecorderSource = """
    (function(){
      if (window.__obserpStatusRecorder) return;
      window.__obserpStatusRecorder = true;
      function note(url, status){
        try {
          var log = JSON.parse(sessionStorage.getItem('__obserpTestStatuses') || '[]');
          log.push(status + ' ' + new URL(url, location.href).pathname);
          sessionStorage.setItem('__obserpTestStatuses', JSON.stringify(log));
        } catch (_) {}
      }
      var nativeFetch = window.fetch;
      window.fetch = function(input){
        var url = typeof input === 'string' ? input : (input && input.url) || String(input);
        return nativeFetch.apply(this, arguments).then(function(res){ note(url, res.status); return res; });
      };
      var open = XMLHttpRequest.prototype.open;
      XMLHttpRequest.prototype.open = function(method, url){
        this.addEventListener('loadend', function(){ note(String(url), this.status); });
        return open.apply(this, arguments);
      };
    })();
    """

  @MainActor
  private func sessionCookie(in wv: WKWebView) async -> HTTPCookie? {
    await wv.configuration.websiteDataStore.httpCookieStore.allCookies()
      .first { $0.name == "obserp_session" && $0.domain == "127.0.0.1" }
  }

  /// Reads back what `stamp` saved: one journal entry, one FEFO issue, one HIS charge. AI memories and
  /// conversations live on the org server, so an unlinked local-only phone answers them with 503 ai_server_unlinked.
  @MainActor
  private func readSavedRecords(_ stamp: String, on wv: WKWebView) async throws -> [String: Any] {
    try await runJS(
      """
      const stamp = '\(stamp)';
      const get = async (path) => {
        const res = await fetch(path, { credentials: 'same-origin' });
        return { status: res.status, data: res.ok ? await res.json() : null };
      };
      const [session, erp, hospital, memories, conversations] = await Promise.all([
        get('/api/auth/session'), get('/api/v2/erp/overview'), get('/api/v2/hospital/overview'),
        get('/api/v2/ai/memories?q=' + encodeURIComponent(stamp)), get('/api/v2/ai/conversations'),
      ]);
      const dgh9 = (hospital.data?.entities || []).find((e) => e.id === 'DGH9')?.tie_out || {};
      return JSON.stringify({
        statuses: [session.status, erp.status, hospital.status, memories.status, conversations.status],
        authenticated: Boolean(session.data?.authenticated),
        journalCount: erp.data?.accounting?.journal_count ?? -1,
        journalSaved: (erp.data?.accounting?.journal_entries || []).some((j) => j.memo === 'ios-shell ' + stamp && j.total_satang === 12345),
        movementCount: erp.data?.supply_chain?.movement_count ?? -1,
        fefoSaved: (erp.data?.supply_chain?.movements || []).some((m) => m.encounter_ref === 'IOS-' + stamp && m.qty === 1),
        hisNet: dgh9.his_net_satang ?? -1,
        hisTied: dgh9.tied === true,
      });
      """,
      on: wv
    )
  }

  @MainActor
  func testLiveSessionAndSavedRecordsSurviveReloadAndBackground() async throws {
    // It writes records, so never against the shared server.
    try XCTSkipUnless(Self.localOnlyKernel && Self.seededFixture, "Needs the embedded seeded kernel (OBSERP_MOBILE_LOCAL_ONLY=1, OBSERP_MOBILE_SEED_FIXTURE=1)")
    let (_, wv, authenticated) = try await waitForLiveWebView()
    XCTAssertTrue(authenticated, "The local-only bootstrap must sign the shell in")

    // The pass-through recorder stays installed: removing user scripts mid-run leaves a WebContent process
    // that WebKit relaunches after a crash without the app's scripts and bridge handler.
    wv.configuration.userContentController.addUserScript(
      WKUserScript(source: Self.statusRecorderSource, injectionTime: .atDocumentStart, forMainFrameOnly: true))
    try await settleFreshDocument(on: wv) { wv.reload() }
    let base = try XCTUnwrap(ObserpKernel.shared.baseURL)

    // The vault cookie must outlive the process: a session-only cookie would sign the user out on every relaunch.
    let stored = await sessionCookie(in: wv)
    let cookie = try XCTUnwrap(stored, "No obserp_session cookie in WKHTTPCookieStore")
    XCTAssertTrue(cookie.isHTTPOnly)
    XCTAssertFalse(cookie.isSessionOnly)
    XCTAssertGreaterThan(cookie.expiresDate ?? .distantPast, Date().addingTimeInterval(3600))
    XCTAssertEqual(cookie.sameSitePolicy, .sameSiteStrict)

    let stamp = String(UUID().uuidString.prefix(8))
    let before = try await readSavedRecords(stamp, on: wv)
    let saved = try await runJS(
      """
      const stamp = '\(stamp)';
      const send = async (path, body) => {
        const res = await fetch(path, {
          method: 'POST', credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
        });
        let data = null;
        try { data = await res.json(); } catch (_) {}
        return { status: res.status, data };
      };
      const asOf = (await (await fetch('/api/v2/hospital/overview', { credentials: 'same-origin' })).json()).as_of;
      const journal = await send('/api/v2/erp/accounting/journal-entries', {
        date: asOf, memo: 'ios-shell ' + stamp,
        lines: [{ account: '1110', debit_satang: 12345 }, { account: '3110', credit_satang: 12345 }],
      });
      const fefo = await send('/api/v2/erp/supply/fefo-allocate', {
        sku: 'MED-PARA-500', qty: 1, warehouse: 'WH-MAIN', department: 'OPD', encounter_ref: 'IOS-' + stamp,
      });
      const his = await send('/api/v2/hospital/his-ingest', { batch: {
        hospital_id: 'DGH9', sending_app: 'HIS', msg_control_id: 'IOS-' + stamp, business_date: asOf,
        charges: [{ txn_ref: 'IOS-T-' + stamp, encounter_ref: 'AN-IOS-' + stamp, cost_center: 'ICU',
          payers: [{ payer_type: 'SELF_PAY', amount_satang: 4321 }] }],
      } });
      const memory = await send('/api/v2/ai/memories', { content: 'iOS shell memory ' + stamp, kind: 'fact' });
      const conversation = await send('/api/v2/ai/conversations', { title: 'iOS shell ' + stamp });
      return JSON.stringify({
        statuses: [journal.status, fefo.status, his.status, memory.status, conversation.status],
        errors: [journal, fefo, his].filter((r) => r.status >= 300).map((r) => r.data),
        unlinked: [memory, conversation].every((r) => r.data?.error === 'ai_server_unlinked'),
        fefoPicked: (fefo.data?.picks || []).reduce((n, p) => n + p.qty, 0),
        hisPosted: his.data?.posted_satang ?? -1,
      });
      """,
      on: wv
    )
    XCTAssertEqual(saved["statuses"] as? [Int], [200, 200, 200, 503, 503], "\(saved["errors"] ?? "")")
    XCTAssertEqual(saved["unlinked"] as? Bool, true, "AI writes on an unlinked phone must report ai_server_unlinked")
    XCTAssertEqual(saved["fefoPicked"] as? Int, 1)
    XCTAssertEqual(saved["hisPosted"] as? Int, 4321)

    func assertSaved(_ phase: String) async throws {
      let after = try await readSavedRecords(stamp, on: wv)
      XCTAssertEqual(after["statuses"] as? [Int], [200, 200, 200, 503, 503], phase)
      XCTAssertEqual(after["authenticated"] as? Bool, true, phase)
      XCTAssertEqual(after["journalCount"] as? Int, ((before["journalCount"] as? Int) ?? -2) + 1, phase)
      XCTAssertEqual(after["movementCount"] as? Int, ((before["movementCount"] as? Int) ?? -2) + 1, phase)
      XCTAssertEqual(after["hisNet"] as? Int, ((before["hisNet"] as? Int) ?? -2) + 4321, phase)
      for key in ["journalSaved", "fefoSaved", "hisTied"] {
        XCTAssertEqual(after[key] as? Bool, true, "\(key) after \(phase)")
      }
    }

    try await settleFreshDocument(on: wv) { wv.reload() }
    try await assertSaved("reload")

    // Background and foreground: WebKit suspends the page, and the shell probes the kernel on the way back.
    NotificationCenter.default.post(name: UIApplication.didEnterBackgroundNotification, object: UIApplication.shared)
    try await Task.sleep(nanoseconds: 500_000_000)
    NotificationCenter.default.post(name: UIApplication.willEnterForegroundNotification, object: UIApplication.shared)
    NotificationCenter.default.post(name: UIApplication.didBecomeActiveNotification, object: UIApplication.shared)
    try await Task.sleep(nanoseconds: 1_500_000_000)
    XCTAssertEqual(ObserpKernel.shared.baseURL, base, "A live kernel must survive the foreground probe")
    XCTAssertEqual(wv.url?.port, base.port)
    _ = try await waitForLiveWebView()
    try await assertSaved("background and foreground")
    let kept = await sessionCookie(in: wv)
    XCTAssertEqual(kept?.value, cookie.value, "The session cookie changed across reload or background")

    let log = try await runJS("return JSON.stringify({ log: JSON.parse(sessionStorage.getItem('__obserpTestStatuses') || '[]') });", on: wv)
    let statuses = (log["log"] as? [String]) ?? []
    XCTAssertGreaterThan(statuses.count, 10, "The status log is vacuous: \(statuses)")
    XCTAssertEqual(statuses.filter { $0.hasPrefix("401 ") }, [], "Unexpected 401s")
    XCTContext.runActivity(named: "HTTP statuses: \(statuses.joined(separator: ", "))") { _ in }
    attachWindowScreenshot(named: "session-after-background")
  }

  #if targetEnvironment(simulator)
  /// Kills the real WebContent process, which only the Simulator allows: there it is a sibling host process.
  @MainActor
  func testLiveShellRecoversFromWebProcessCrash() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    try XCTSkipUnless(wv.responds(to: NSSelectorFromString("_webProcessIdentifier")), "WebKit no longer exposes the web process id")
    func webProcessID() throws -> Int32 {
      try XCTUnwrap((wv.value(forKey: "_webProcessIdentifier") as? NSNumber)?.int32Value)
    }

    // The shell reloads a crashed page itself (its delegate turns off WebKit's own retry).
    let first = try webProcessID()
    try await settleFreshDocument(on: wv) { XCTAssertEqual(kill(first, SIGKILL), 0) }

    // A second crash straight away is a crash loop: the shell leaves the page blank...
    XCTAssertEqual(kill(try webProcessID(), SIGKILL), 0)
    try await waitUntil("WebKit reports the crashed page", timeout: 5) { wv.url == nil }
    try await Task.sleep(nanoseconds: 1_000_000_000)

    // ...which the shell reloads the next time the app comes to the foreground.
    vc.recoverKernelIfUnreachable()
    _ = try await waitForLiveWebView()
    XCTAssertTrue(ObserpKernel.shared.allowsNavigation(to: try XCTUnwrap(wv.url)))
  }
  #endif

  func testKernelProbeTellsALiveListenerFromADeadOne() throws {
    _ = try ObserpKernel.shared.startEntryURL()
    let alive = expectation(description: "live kernel answers")
    ObserpKernel.probe(try XCTUnwrap(ObserpKernel.shared.baseURL)) { answered in
      XCTAssertTrue(answered)
      alive.fulfill()
    }
    // Nothing listens on tcpmux, so this is the refused connection a reclaimed socket produces.
    let dead = expectation(description: "dead listener is reported")
    ObserpKernel.probe(URL(string: "http://127.0.0.1:1")!) { answered in
      XCTAssertFalse(answered)
      dead.fulfill()
    }
    wait(for: [alive, dead], timeout: 10)
  }

  @MainActor
  func testLiveShellRetriesTheKernelBootAfterAStartError() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    // What a failed ObserpMobileStart (no loopback port, unwritable data dir) leaves on screen.
    vc.showKernelError("listen loopback: <test>")
    try await waitUntil("the kernel error page shows") { !wv.isLoading && wv.url.map(ObserpKernel.isLoopbackKernelURL) != true }
    let page = try await runJS("return JSON.stringify({ text: document.body ? document.body.innerText : '' });", on: wv)
    XCTAssertTrue(((page["text"] as? String) ?? "").contains("listen loopback: <test>"), "The error must show, HTML-escaped: \(page)")
    XCTAssertTrue(vc.kernelBootFailed)

    // Before the retry the error page was a dead end: it is not a loopback page, so the probe left it alone.
    vc.recoverKernelIfUnreachable()
    try await waitUntil("the shell loads the kernel again") { wv.url.map(ObserpKernel.isLoopbackKernelURL) == true }
    _ = try await waitForLiveWebView()
    XCTAssertFalse(vc.kernelBootFailed)
  }

  @MainActor
  func testLiveShellRebootsAnUnreachableKernel() async throws {
    let (vc, wv, _) = try await waitForLiveWebView()
    let oldBase = try XCTUnwrap(ObserpKernel.shared.baseURL)

    // A healthy kernel survives the foreground probe untouched.
    vc.recoverKernelIfUnreachable()
    try await Task.sleep(nanoseconds: 1_500_000_000)
    XCTAssertEqual(ObserpKernel.shared.baseURL, oldBase)
    XCTAssertEqual(wv.url?.port, oldBase.port)

    _ = try ObserpKernel.shared.startEntryURL(replacing: URL(string: "http://127.0.0.1:1")!)
    XCTAssertEqual(ObserpKernel.shared.baseURL, oldBase, "A stale base must not restart the live kernel")

    // What the shell does once the probe reports a dead listener.
    try await settleFreshDocument(on: wv) { vc.bootLocalKernel(replacing: oldBase) }
    let secondBase = try XCTUnwrap(ObserpKernel.shared.baseURL)
    XCTAssertNotEqual(secondBase, oldBase)
    XCTAssertEqual(wv.url?.port, secondBase.port)

    // The page outlives its kernel, as after another scene already restarted it.
    try await settleFreshDocument(on: wv) {
      ObserpKernel.shared.stop()
      XCTAssertNil(ObserpKernel.shared.baseURL)
      vc.recoverKernelIfUnreachable()
    }
    let thirdBase = try XCTUnwrap(ObserpKernel.shared.baseURL)
    XCTAssertTrue(ObserpKernel.isLoopbackKernelURL(thirdBase))
    XCTAssertEqual(wv.url?.port, thirdBase.port)
  }
}
