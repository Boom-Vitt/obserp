//go:build desktop && darwin

// Native reminders for the desktop app. The local ERP page in the (possibly hidden) window posts
// {title, body} to window.webkit.messageHandlers.obserpNotify when one of the signed-in user's
// reminders fires (ui/src/lib/reminders.ts); this posts it through UNUserNotificationCenter, so it
// carries the obserp icon. Clicking it brings the window back on the reminders page. Only the main
// frame of the loopback ERP page may post, text is bounded and posts are rate limited.
//
// Self-check, no Go needed:
//   clang -DOBSERP_NOTIFY_SELFTEST -framework Foundation -framework AppKit -framework WebKit \
//     -framework UserNotifications notify_darwin.m -o /tmp/obserp-notify && /tmp/obserp-notify

#import <AppKit/AppKit.h>
#import <UserNotifications/UserNotifications.h>
#import <WebKit/WebKit.h>

static BOOL loopbackOrigin(NSString *scheme, NSString *host) {
  return ([scheme isEqualToString:@"http"] || [scheme isEqualToString:@"https"]) &&
         [@[@"localhost", @"127.0.0.1", @"::1", @"[::1]"] containsObject:host.lowercaseString];
}

static NSString *bounded(id value, NSUInteger max) {
  if (![value isKindOfClass:[NSString class]]) return nil;
  NSString *s = [(NSString *)value stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
  if (s.length == 0) return nil;
  return s.length > max ? [[s substringToIndex:max] stringByAppendingString:@"…"] : s;
}

// The notification a message may post, or nil. now is seconds; at most 10 posts per minute.
static UNMutableNotificationContent *contentFor(id body, NSString *scheme, NSString *host, BOOL mainFrame, NSTimeInterval now) {
  static NSTimeInterval window[10];
  static NSUInteger next;
  if (!mainFrame || !loopbackOrigin(scheme, host) || ![body isKindOfClass:[NSDictionary class]]) return nil;
  NSString *title = bounded(((NSDictionary *)body)[@"title"], 80), *text = bounded(((NSDictionary *)body)[@"body"], 240);
  if (!title || !text || now - window[next] < 60) return nil;
  window[next] = now;
  next = (next + 1) % 10;
  UNMutableNotificationContent *content = [[UNMutableNotificationContent new] autorelease];
  content.title = title;
  content.body = text;
  content.sound = [UNNotificationSound defaultSound];
  return content;
}

@interface ObserpNotifier : NSObject <WKScriptMessageHandler, UNUserNotificationCenterDelegate>
@property(nonatomic, assign) WKWebView *webView;
@end

@implementation ObserpNotifier
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
  WKSecurityOrigin *origin = message.frameInfo.securityOrigin;
  UNMutableNotificationContent *content = contentFor(message.body, origin.protocol, origin.host, message.frameInfo.isMainFrame,
                                                     [NSDate timeIntervalSinceReferenceDate]);
  if (!content) return;
  UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:[[NSUUID UUID] UUIDString] content:content trigger:nil];
  UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
  [request retain];
  // macOS asks the owner once; a refusal leaves the in-app toast and the reminders page.
  [center requestAuthorizationWithOptions:(UNAuthorizationOptionAlert | UNAuthorizationOptionSound)
                        completionHandler:^(BOOL granted, NSError *error) {
                          if (granted) [center addNotificationRequest:request withCompletionHandler:nil];
                          [request release];
                        }];
}

// Show it even while the window is in front.
- (void)userNotificationCenter:(UNUserNotificationCenter *)center willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))completionHandler {
  completionHandler(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList | UNNotificationPresentationOptionSound);
}

- (void)userNotificationCenter:(UNUserNotificationCenter *)center didReceiveNotificationResponse:(UNNotificationResponse *)response
         withCompletionHandler:(void (^)(void))completionHandler {
  dispatch_async(dispatch_get_main_queue(), ^{
    [NSApp unhide:nil];
    [NSApp activateIgnoringOtherApps:YES];
    [self.webView.window makeKeyAndOrderFront:nil];
    NSURL *url = self.webView.URL;
    if (url && loopbackOrigin(url.scheme, url.host)) {
      [self.webView evaluateJavaScript:@"location.assign('/reminders')" completionHandler:nil];
    }
  });
  completionHandler();
}
@end

static WKWebView *findWebView(NSView *view) {
  if ([view isKindOfClass:[WKWebView class]]) return (WKWebView *)view;
  for (NSView *child in view.subviews) {
    WKWebView *found = findWebView(child);
    if (found) return found;
  }
  return nil;
}

// Installs the handler on the window's webview once. Returns 0 outside a signed .app bundle
// (UNUserNotificationCenter needs a bundle identifier) or before the webview exists.
int obserpInstallNotifications(void) {
  static ObserpNotifier *notifier;
  if (notifier || [[NSBundle mainBundle] bundleIdentifier] == nil) return notifier != nil;
  for (NSWindow *window in [NSApp windows]) {
    WKWebView *webView = findWebView(window.contentView);
    if (!webView) continue;
    notifier = [ObserpNotifier new];
    notifier.webView = webView;
    [webView.configuration.userContentController addScriptMessageHandler:notifier name:@"obserpNotify"];
    [UNUserNotificationCenter currentNotificationCenter].delegate = notifier;
    return 1;
  }
  return 0;
}

#ifdef OBSERP_NOTIFY_SELFTEST
#include <assert.h>

int main(void) {
  @autoreleasepool {
    NSDictionary *ok = @{@"title" : @"เตือนความจำ", @"body" : @"ส่งรายงานให้บัญชี"};
    assert(contentFor(ok, @"http", @"127.0.0.1", YES, 1000) != nil);
    assert([contentFor(ok, @"http", @"localhost", YES, 1001).body isEqualToString:@"ส่งรายงานให้บัญชี"]);
    // Not the ERP page's main frame, another origin, or a malformed message: nothing posts.
    assert(contentFor(ok, @"http", @"127.0.0.1", NO, 1002) == nil);
    assert(contentFor(ok, @"https", @"evil.example", YES, 1002) == nil);
    assert(contentFor(ok, @"http", @"localhost.evil.example", YES, 1002) == nil);
    assert(contentFor(@"hi", @"http", @"127.0.0.1", YES, 1002) == nil);
    assert(contentFor(@{@"title" : @"x"}, @"http", @"127.0.0.1", YES, 1002) == nil);
    assert(contentFor(@{@"title" : @"x", @"body" : @"  "}, @"http", @"127.0.0.1", YES, 1002) == nil);
    NSString *longText = [@"" stringByPaddingToLength:1000 withString:@"ก" startingAtIndex:0];
    assert(contentFor(@{@"title" : @"x", @"body" : longText}, @"http", @"127.0.0.1", YES, 1003).body.length == 241);
    // 10 per minute: the 3 above plus 7 more pass, the 11th waits for the window to slide.
    for (int i = 0; i < 7; i++) assert(contentFor(ok, @"http", @"127.0.0.1", YES, 1004) != nil);
    assert(contentFor(ok, @"http", @"127.0.0.1", YES, 1005) == nil);
    assert(contentFor(ok, @"http", @"127.0.0.1", YES, 1061) != nil);
    puts("ok");
  }
  return 0;
}
#endif

// From Go's OnDomReady: AppKit wants the main thread.
void obserpInstallNotificationsAsync(void) {
  dispatch_async(dispatch_get_main_queue(), ^{
    if (!obserpInstallNotifications()) NSLog(@"obserp: native reminders unavailable (not an app bundle or no webview)");
  });
}
