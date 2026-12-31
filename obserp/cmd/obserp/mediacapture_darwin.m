//go:build desktop && darwin

// Wails v2 makes its WailsContext the window's WKUIDelegate but does not
// implement the media-capture permission callback. WebKit then asks "Allow
// localhost to use your microphone?" itself on every page load, on top of the
// one macOS prompt. This adds the callback to that class at startup: the local
// ERP page is granted, anything else keeps WebKit's own prompt. macOS still
// asks the user once, with the Info.plist text from packaging/macos/make-dmg.sh.
//
// Self-check, no Go needed:
//   clang -DOBSERP_MEDIACAPTURE_SELFTEST -framework Foundation -framework WebKit \
//     mediacapture_darwin.m -o /tmp/mediacapture && /tmp/mediacapture

#import <WebKit/WebKit.h>
#import <objc/message.h>
#import <objc/runtime.h>

// Exact names only. Narrower than policy.AllowEndpoint on purpose: another
// 127.x address just falls back to WebKit's prompt.
static BOOL ownOrigin(WKSecurityOrigin *origin) {
  NSString *scheme = origin.protocol, *host = origin.host;
  if (![scheme isEqualToString:@"http"] && ![scheme isEqualToString:@"https"]) {
    return NO;
  }
  return [host isEqualToString:@"localhost"] || [host isEqualToString:@"127.0.0.1"] ||
    [host isEqualToString:@"::1"] || [host isEqualToString:@"[::1]"];
}

API_AVAILABLE(macos(12.0))
static void requestMediaCapture(id self, SEL _cmd, WKWebView *webView, WKSecurityOrigin *origin,
    WKFrameInfo *frame, WKMediaCaptureType type, void (^decisionHandler)(WKPermissionDecision)) {
  BOOL own = ownOrigin(origin) && ownOrigin(frame.securityOrigin);
  decisionHandler(own ? WKPermissionDecisionGrant : WKPermissionDecisionPrompt);
}

// Returns 1 when the callback was added. 0 means the class is missing or
// already has one (a later Wails), and that implementation is left in place.
int obserpInstallMediaCaptureGrant(void) {
  if (@available(macOS 12.0, *)) {
    Class context = objc_getClass("WailsContext");
    return context != Nil && class_addMethod(context,
      @selector(webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:),
      (IMP)requestMediaCapture, "v@:@@@q@?");
  }
  return 0;
}

#ifdef OBSERP_MEDIACAPTURE_SELFTEST
#include <assert.h>

@interface WailsContext : NSObject
@end
@implementation WailsContext
@end
@interface FakeOrigin : NSObject
@property(copy) NSString *protocol, *host;
@end
@implementation FakeOrigin
@end
@interface FakeFrame : NSObject
@property(retain) FakeOrigin *securityOrigin;
@end
@implementation FakeFrame
@end

static FakeOrigin *fake(NSString *url) {
  NSURL *parsed = [NSURL URLWithString:url];
  FakeOrigin *origin = [FakeOrigin new];
  origin.protocol = parsed.scheme;
  origin.host = parsed.host;
  return origin;
}

static WKPermissionDecision decide(NSString *top, NSString *frameURL) {
  FakeFrame *frame = [FakeFrame new];
  frame.securityOrigin = fake(frameURL);
  __block WKPermissionDecision got = WKPermissionDecisionDeny;
  ((void (*)(id, SEL, id, id, id, WKMediaCaptureType, void (^)(WKPermissionDecision)))objc_msgSend)(
    [WailsContext new],
    @selector(webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:),
    nil, fake(top), frame, WKMediaCaptureTypeMicrophone, ^(WKPermissionDecision decision) { got = decision; });
  return got;
}

int main(void) {
  assert(obserpInstallMediaCaptureGrant() == 1);
  assert(obserpInstallMediaCaptureGrant() == 0);
  for (NSString *own in @[@"http://localhost:3100", @"http://127.0.0.1:3100", @"http://[::1]:3100"]) {
    assert(decide(own, own) == WKPermissionDecisionGrant);
  }
  for (NSString *other in @[@"https://example.com", @"http://127.evil.example", @"http://localhost.evil.example",
         @"wails://wails/", @"file:///tmp/x.html"]) {
    assert(decide(other, other) == WKPermissionDecisionPrompt);
    assert(decide(@"http://localhost:3100", other) == WKPermissionDecisionPrompt);
    assert(decide(other, @"http://localhost:3100") == WKPermissionDecisionPrompt);
  }
  puts("ok");
  return 0;
}
#endif
