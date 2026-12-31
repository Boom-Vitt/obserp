import UIKit
import XCTest

/// Run against a dedicated linked-server fixture. Only the UI test runner receives the password.
final class SessionUITests: XCTestCase {
  private let app = XCUIApplication()
  private var web: XCUIElement { app.webViews.firstMatch }

  #if targetEnvironment(simulator)
  func testLightOfflineStage() throws {
    try checkOfflineStage("light", expected: [246, 246, 247])
  }

  func testDarkOfflineStage() throws {
    try checkOfflineStage("dark", expected: [0, 0, 0])
  }

  private func checkOfflineStage(_ theme: String, expected: [UInt8]) throws {
    app.launchArguments = ["-UITesting", "-UITestingOffline", "-obserp_theme_preference", theme]
    app.launch()
    defer { app.terminate() }
    let error = web.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Kernel Error"))
    XCTAssertTrue(error.firstMatch.waitForExistence(timeout: 10))
    // Sample empty space below the error text, away from system bars.
    let image = try XCTUnwrap(web.screenshot().image.cgImage)
    let sample = try XCTUnwrap(image.cropping(to: CGRect(x: image.width / 2, y: image.height * 3 / 4, width: 1, height: 1)))
    let space = try XCTUnwrap(CGColorSpace(name: CGColorSpace.sRGB))
    let pixel = try XCTUnwrap(CGContext(data: nil, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4,
      space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
    pixel.draw(sample, in: CGRect(x: 0, y: 0, width: 1, height: 1))
    let rgb = try XCTUnwrap(pixel.data).assumingMemoryBound(to: UInt8.self)
    for channel in 0..<3 {
      XCTAssertEqual(Int(rgb[channel]), Int(expected[channel]), accuracy: 1, "\(theme) channel \(channel)")
    }
  }
  #endif

  private func buttons(_ en: String, _ th: String) -> XCUIElementQuery {
    web.buttons.matching(NSPredicate(format: "label == %@ OR label == %@", en, th))
  }

  private func openFromHomeScreen() {
    let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    XCUIDevice.shared.press(.home)
    let screen = springboard.frame
    let origin = springboard.coordinate(withNormalizedOffset: .zero)
    for page in 0..<7 {
      // SpringBoard can report the previous page's icon frames during its slide animation.
      Thread.sleep(forTimeInterval: 0.65)
      for icon in springboard.icons.matching(identifier: "obserp").allElementsBoundByIndex {
        let frame = icon.frame
        guard frame.width > 15, frame.height > 15, screen.contains(frame) else { continue }
        origin.withOffset(CGVector(dx: frame.midX - screen.minX, dy: frame.midY - screen.minY)).tap()
        if app.wait(for: .runningForeground, timeout: 8) { return }
        XCUIDevice.shared.press(.home)
      }
      if page < 3 { springboard.swipeRight() } else { springboard.swipeLeft() }
    }
    XCTFail("Could not open the installed obserp icon")
  }

  private func signIn() throws {
    let env = ProcessInfo.processInfo.environment
    let password = try XCTUnwrap(env["SESSION_FIXTURE_PASSWORD"])
    let signIn = buttons("Sign In", "เข้าสู่ระบบ")
    XCTAssertTrue(signIn.firstMatch.waitForExistence(timeout: 25))
    signIn.firstMatch.tap()
    let email = web.textFields.firstMatch
    email.tap()
    email.typeText(try XCTUnwrap(env["SESSION_FIXTURE_EMAIL"]))
    let secret = web.secureTextFields.firstMatch
    secret.tap()
    UIPasteboard.general.setItems([["public.utf8-plain-text": password]], options: [
      .localOnly: true, .expirationDate: Date().addingTimeInterval(30),
    ])
    secret.press(forDuration: 1)
    let paste = app.descendants(matching: .any).matching(identifier: "Paste").firstMatch
    XCTAssertTrue(paste.waitForExistence(timeout: 5), "System paste action missing")
    paste.tap()
    let filled = NSPredicate { _, _ in (secret.value as? String)?.count == password.count }
    XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: filled, object: nil)], timeout: 5), .completed)
    if app.buttons["Done"].exists { app.buttons["Done"].tap() }
    let submit = signIn.allElementsBoundByIndex.last
    try XCTUnwrap(submit).tap()
  }

  private func assertWorkspace() throws {
    XCTAssertTrue(buttons("Sign Out", "ออกจากระบบ").firstMatch.waitForExistence(timeout: 20), "Signed-in workspace missing")
    let name = try XCTUnwrap(ProcessInfo.processInfo.environment["SESSION_FIXTURE_WORKSPACE"])
    XCTAssertTrue(web.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS[c] %@", name)).firstMatch.exists,
      "Expected the fixture workspace")
  }

  func testSignedInWorkspaceSurvivesColdLaunch() throws {
    continueAfterFailure = false
    app.launch()
    try signIn()
    try assertWorkspace()
    XCUIDevice.shared.press(.home)
    app.terminate()
    openFromHomeScreen()
    try XCTContext.runActivity(named: "Same workspace after cold icon launch") { _ in try assertWorkspace() }
    app.terminate()
  }

  /// Run from the signed-out screen on a dedicated simulator.
  func testSignInLanguageSurvivesColdIconLaunch() {
    continueAfterFailure = false
    app.launch()
    XCTAssertTrue(web.secureTextFields.firstMatch.waitForExistence(timeout: 25))
    let english = web.buttons["Switch to Thai"]
    let thai = web.buttons["เปลี่ยนเป็นภาษาอังกฤษ"]
    for (language, other) in [(english, thai), (thai, english)] {
      if !language.exists { other.tap() }
      XCTAssertTrue(language.waitForExistence(timeout: 5))
      app.terminate()
      openFromHomeScreen()
      XCTAssertTrue(language.waitForExistence(timeout: 25), "Sign-in language changed on cold launch")
    }
  }

  /// The host fixture revokes this session while the app is stopped,
  /// then renames the request file in the test runner's tmp directory to session-revoked.
  func testRevokedSessionReturnsToSignIn() throws {
    continueAfterFailure = false
    app.launch()
    let settled = NSPredicate { _, _ in
      self.buttons("Sign In", "เข้าสู่ระบบ").firstMatch.exists || self.buttons("Sign Out", "ออกจากระบบ").firstMatch.exists
    }
    XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: settled, object: nil)], timeout: 25), .completed)
    if buttons("Sign In", "เข้าสู่ระบบ").firstMatch.exists { try signIn() }
    try assertWorkspace()
    app.terminate()

    let files = FileManager.default
    let request = files.temporaryDirectory.appendingPathComponent("revoke-session")
    let receipt = files.temporaryDirectory.appendingPathComponent("session-revoked")
    if files.fileExists(atPath: receipt.path) { try files.removeItem(at: receipt) }
    let nonce = Data(UUID().uuidString.utf8)
    try nonce.write(to: request, options: .atomic)
    defer {
      try? files.removeItem(at: request)
      try? files.removeItem(at: receipt)
    }
    let revoked = NSPredicate { _, _ in (try? Data(contentsOf: receipt)) == nonce }
    XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: revoked, object: nil)], timeout: 45), .completed,
      "The fixture must confirm server-side revocation before the next launch")

    openFromHomeScreen()
    XCTAssertTrue(web.secureTextFields.firstMatch.waitForExistence(timeout: 25))
    XCTAssertTrue(buttons("Sign In", "เข้าสู่ระบบ").firstMatch.exists)
    XCTAssertFalse(buttons("Sign Out", "ออกจากระบบ").firstMatch.exists)
    XCTAssertFalse(web.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@ OR label CONTAINS[c] %@", "authentication_required", "HTTP 401")).firstMatch.exists)
  }
}
