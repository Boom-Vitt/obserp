import Foundation

struct WorkPushEnrollment {
  let scope: String
  let session: String
  let org: String
  let site: String
  let environment: String
  let prompt: Bool

  static var environment: String {
    switch Bundle.main.object(forInfoDictionaryKey: "ObserpPushEnvironment") as? String {
    case "development": return "sandbox"
    case "production": return "production"
    default: return ""
    }
  }

  init?(_ notice: [String: Any], build: String) {
    guard let scope = notice["scope"] as? String, UUID(uuidString: scope) != nil,
      let org = notice["org"] as? String, UUID(uuidString: org) != nil,
      let session = notice["session"] as? String, UUID(uuidString: session) != nil,
      let site = notice["site"] as? String,
      site == "*" || (site.utf8.count <= 40 && site.range(of: #"^[A-Za-z0-9][A-Za-z0-9_-]{0,39}\z"#, options: .regularExpression) != nil),
      let prompt = notice["prompt"] as? Bool,
      ["production","sandbox"].contains(build), let environment = notice["environment"] as? String, environment == build
    else { return nil }
    self.scope = scope
    self.session = session
    self.org = org
    self.site = site
    self.environment = environment
    self.prompt = prompt
  }

  // Run in WebKit's isolated client world. Only a success flag can cross to the page.
  static let enroll = """
    if (location.origin !== origin || location.protocol !== 'https:') return false;
    const response = await fetch('/api/v2/workflow/push', {
      method: 'POST', cache: 'no-store', credentials: 'same-origin', redirect: 'error', mode: 'same-origin',
      headers: {'Content-Type':'application/json','X-Obserp-Operating-Org':org,'X-Obserp-Operating-Site':site},
      body: JSON.stringify(payload)
    });
    if (!response.ok) return false;
    const data = await response.json();
    return data.registered === true && data.configured === true && data.environment === payload.environment;
    """
}

final class MobilePushState {
  private let defaults: UserDefaults
  private var pendingTap = false
  private let cleanupKey = "mobilePushCleanupRequired"

  init(defaults: UserDefaults = .standard) { self.defaults = defaults }
  var cleanupRequired: Bool { defaults.bool(forKey: cleanupKey) }
  func markEnrollment() { defaults.set(true, forKey: cleanupKey) }
  func queueTap() { pendingTap = true }

  func takeTap() -> Bool {
    let tapped = pendingTap
    pendingTap = false
    return tapped
  }

  func disable() {
    pendingTap = false
    defaults.removeObject(forKey: cleanupKey)
  }
}
