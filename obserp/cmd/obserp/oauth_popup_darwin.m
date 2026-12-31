//go:build desktop && darwin

// Opens compact native OAuth popup windows inside obserp Desktop for Meta
// Facebook Login without leaving the native app into an external browser.
// Allowlisted solely to Facebook/Instagram OAuth, private .ts.net, and loopback.

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

static BOOL providerURL(NSURL *url) {
  NSString *host = url.host.lowercaseString;
  if (!host || ![url.scheme.lowercaseString isEqualToString:@"https"] || url.user || url.password) return NO;
  for (NSString *domain in @[@"facebook.com", @"fb.com", @"instagram.com"]) {
    if ([host isEqualToString:domain] || [host hasSuffix:[@"." stringByAppendingString:domain]]) return YES;
  }
  return NO;
}

static BOOL workspaceURL(NSURL *url) {
  NSString *host = url.host.lowercaseString, *scheme = url.scheme.lowercaseString;
  if (!host || url.user || url.password) return NO;
  if ([scheme isEqualToString:@"https"] && [host hasSuffix:@".ts.net"]) return YES;
  return ([scheme isEqualToString:@"http"] || [scheme isEqualToString:@"https"]) &&
         [@[@"localhost", @"127.0.0.1", @"::1", @"[::1]"] containsObject:host];
}

static BOOL sameEndpoint(NSURL *a, NSURL *b) {
  return a && b && [a.scheme.lowercaseString isEqual:b.scheme.lowercaseString] &&
         [a.host.lowercaseString isEqual:b.host.lowercaseString] &&
         (a.port == b.port || [a.port isEqual:b.port]) && [a.path isEqual:b.path] && !b.user && !b.password;
}

@interface ObserpOAuthPopupDelegate : NSObject <WKUIDelegate, WKNavigationDelegate, NSWindowDelegate>
@property(nonatomic, retain) NSURL *waitURL;
@property(nonatomic, retain) NSURL *callbackURL;
@property(nonatomic, assign) NSWindow *popupWindow;
@property(nonatomic, assign) NSMutableArray *retainList;
@end

@implementation ObserpOAuthPopupDelegate
- (void)dealloc {
  [_waitURL release];
  [_callbackURL release];
  [super dealloc];
}

- (void)webView:(WKWebView *)webView decidePolicyForNavigationAction:(WKNavigationAction *)action
 decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
  NSURL *url = action.request.URL;
  BOOL allowed = sameEndpoint(self.waitURL, url) || sameEndpoint(self.callbackURL, url) || providerURL(url);
  if (action.targetFrame.isMainFrame && !self.callbackURL && providerURL(url)) {
    for (NSURLQueryItem *item in [NSURLComponents componentsWithURL:url resolvingAgainstBaseURL:NO].queryItems) {
      if (![item.name isEqual:@"redirect_uri"]) continue;
      NSURL *callback = [NSURL URLWithString:item.value];
      if (workspaceURL(callback) && [callback.path isEqual:@"/oauth/meta/callback"]) self.callbackURL = callback;
      break;
    }
  }
  decisionHandler(allowed ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)webView decidePolicyForNavigationResponse:(WKNavigationResponse *)response
 decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
  NSURL *url = response.response.URL;
  BOOL allowed = sameEndpoint(self.waitURL, url) || sameEndpoint(self.callbackURL, url) || providerURL(url);
  decisionHandler(allowed ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}

- (void)webViewDidClose:(WKWebView *)webView {
  NSWindow *win = self.popupWindow;
  if (win != nil) {
    [win close];
  }
}

- (void)windowWillClose:(NSNotification *)notification {
  NSWindow *win = self.popupWindow;
  self.popupWindow = nil;
  if (win != nil) {
    win.delegate = nil;
    [win autorelease];
  }
  [self.retainList removeObject:self];
}
@end

static NSMutableArray *popupDelegates(void) {
  static NSMutableArray *list = nil;
  static dispatch_once_t once;
  dispatch_once(&once, ^{
    list = [NSMutableArray new];
  });
  return list;
}

static WKWebView *createPopupWebView(id self, SEL _cmd, WKWebView *webView,
                                     WKWebViewConfiguration *configuration,
                                     WKNavigationAction *navigationAction,
                                     WKWindowFeatures *windowFeatures) {
  NSURL *targetURL = navigationAction.request.URL;
  NSURL *waitURL = [NSURL URLWithString:@"/oauth/meta/wait" relativeToURL:webView.URL].absoluteURL;
  if (!navigationAction.sourceFrame.isMainFrame || !workspaceURL(webView.URL) ||
      !sameEndpoint(waitURL, targetURL)) {
    return nil;
  }
  NSRect parentFrame = webView.window ? webView.window.frame : NSMakeRect(160, 120, 1080, 760);
  CGFloat w = 540.0, h = 700.0;
  CGFloat x = NSMidX(parentFrame) - w / 2.0;
  CGFloat y = NSMidY(parentFrame) - h / 2.0;

  NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable;
  NSWindow *popupWin = [[NSWindow alloc] initWithContentRect:NSMakeRect(x, y, w, h)
                                                   styleMask:style
                                                     backing:NSBackingStoreBuffered
                                                       defer:NO];
  popupWin.title = @"Facebook Login — obserp";
  popupWin.releasedWhenClosed = NO;

  // Wails installs native message handlers and scripts on the main controller.
  // The provider window uses its own controller with no host bindings.
  configuration.userContentController = [[[WKUserContentController alloc] init] autorelease];
  WKWebView *popupWV = [[[WKWebView alloc] initWithFrame:popupWin.contentView.bounds configuration:configuration] autorelease];
  popupWV.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

  ObserpOAuthPopupDelegate *del = [ObserpOAuthPopupDelegate new];
  del.waitURL = waitURL;
  del.popupWindow = popupWin;
  del.retainList = popupDelegates();
  [del.retainList addObject:del];
  [del release];

  popupWV.navigationDelegate = del;
  popupWV.UIDelegate = del;
  popupWin.delegate = del;
  popupWin.contentView = popupWV;
  [popupWin makeKeyAndOrderFront:nil];
  return popupWV;
}

int obserpInstallOAuthPopup(void) {
  Class context = objc_getClass("WailsContext");
  return context != Nil && class_addMethod(context,
    @selector(webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:),
    (IMP)createPopupWebView, "@@:@@@@");
}
