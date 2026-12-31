//go:build desktop && darwin

// Wails v2 sets WailsContext as the main WKWebView's navigationDelegate,
// implementing only webView:didFinishNavigation:. When WebKit's WebContent
// process terminates or a local load fails with a connection error across a
// server restart, the window stays blank until manually reopened or reloaded.
// This adds only the missing navigation delegate callbacks at startup:
//   1. On webViewWebContentProcessDidTerminate, reload the app URL once.
//   2. On -1004 (provisional) or -1005 (after commit) connection failure to the
//      desktop shell's own app origin, retry loading that URL every 1 s for up to 60 s.
//
// Self-check, no Go needed:
//   clang -DOBSERP_RECONNECT_SELFTEST -framework AppKit -framework Foundation -framework WebKit \
//     -framework UniformTypeIdentifiers reconnect_darwin.m -o /tmp/reconnect && /tmp/reconnect

#import <AppKit/AppKit.h>
#import <CommonCrypto/CommonDigest.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <fcntl.h>
#include <pthread.h>
#include <unistd.h>

static const NSTimeInterval kObserpRetryInterval = 1.0;
static const int kObserpMaxRetries = 60;
static char kReconnectAssocKey;
static IMP gOrigDidFinishNav = NULL;
static pthread_mutex_t gOriginMu = PTHREAD_MUTEX_INITIALIZER;
static NSURL *gAllowedOrigin = nil;

@protocol ObserpReloadableWebView <NSObject>
@property(nonatomic, readonly, copy) NSURL *URL;
- (WKNavigation *)loadRequest:(NSURLRequest *)request;
@end

static BOOL localLoopbackURL(NSURL *url) {
  if (!url || url.user.length || url.password.length) {
    return NO;
  }
  NSString *scheme = url.scheme.lowercaseString;
  NSString *host = url.host.lowercaseString;
  if (![scheme isEqualToString:@"http"] && ![scheme isEqualToString:@"https"]) {
    return NO;
  }
  return [host isEqualToString:@"localhost"] || [host isEqualToString:@"127.0.0.1"] ||
         [host isEqualToString:@"::1"] || [host isEqualToString:@"[::1]"];
}

static int effectivePort(NSURL *url) {
  if (url.port) {
    return [url.port intValue];
  }
  return [url.scheme.lowercaseString isEqualToString:@"https"] ? 443 : 80;
}

static BOOL matchesAppOrigin(NSURL *url) {
  if (!localLoopbackURL(url)) {
    return NO;
  }
  pthread_mutex_lock(&gOriginMu);
  NSURL *allowed = [gAllowedOrigin retain];
  pthread_mutex_unlock(&gOriginMu);
  if (!allowed) {
    return NO;
  }
  BOOL ok = [allowed.scheme.lowercaseString isEqualToString:url.scheme.lowercaseString] &&
            [allowed.host.lowercaseString isEqualToString:url.host.lowercaseString] &&
            effectivePort(allowed) == effectivePort(url);
  [allowed release];
  return ok;
}

void obserpSetReconnectTarget(const char *rawURL) {
  @autoreleasepool {
    NSURL *parsed = nil;
    if (rawURL && rawURL[0]) {
      NSString *str = [NSString stringWithUTF8String:rawURL];
      if (str) {
        parsed = [NSURL URLWithString:str];
      }
    }
    pthread_mutex_lock(&gOriginMu);
    [gAllowedOrigin release];
    gAllowedOrigin = localLoopbackURL(parsed) ? [parsed retain] : nil;
    pthread_mutex_unlock(&gOriginMu);
  }
}

static NSURL *connectionFailureTarget(NSError *error, id<ObserpReloadableWebView> webView) {
  if (!error || ![error.domain isEqualToString:NSURLErrorDomain]) {
    return nil;
  }
  if (error.code != NSURLErrorCannotConnectToHost && error.code != NSURLErrorNetworkConnectionLost) {
    return nil;
  }
  NSURL *u = nil;
  id failing = error.userInfo[NSURLErrorFailingURLErrorKey];
  if ([failing isKindOfClass:[NSURL class]]) {
    u = (NSURL *)failing;
  } else {
    id raw = error.userInfo[@"NSErrorFailingURLStringKey"];
    if ([raw isKindOfClass:[NSString class]]) {
      u = [NSURL URLWithString:(NSString *)raw];
    }
  }
  if (!u && webView) {
    u = webView.URL;
  }
  return matchesAppOrigin(u) ? u : nil;
}

@interface ObserpReconnectController : NSObject
@property(nonatomic, assign) id<ObserpReloadableWebView> webView;
@property(nonatomic, retain) NSURL *targetURL;
@property(nonatomic, retain) NSURL *lastERPURL;
@property(nonatomic, retain) NSTimer *retryTimer;
@property(nonatomic, assign) int retriesRemaining;
@property(nonatomic, assign) BOOL retrying;
@property(nonatomic, assign) BOOL reloadedAfterTerminate;
@property(nonatomic, assign) BOOL stopped;
@end

@implementation ObserpReconnectController

- (void)dealloc {
  _stopped = YES;
  [_retryTimer invalidate];
  [_retryTimer release];
  [_targetURL release];
  [_lastERPURL release];
  [super dealloc];
}

- (void)recordCommittedURL:(NSURL *)url {
  if (matchesAppOrigin(url)) {
    self.lastERPURL = url;
  }
}

- (void)finishNavigation:(NSURL *)url {
  if (matchesAppOrigin(url)) {
    self.lastERPURL = url;
  }
  [self.retryTimer invalidate];
  self.retryTimer = nil;
  self.retrying = NO;
  self.retriesRemaining = 0;
  self.reloadedAfterTerminate = NO;
}

- (void)loadTargetOnce {
  NSURL *target = self.targetURL;
  if (self.stopped || !self.webView || !matchesAppOrigin(target)) {
    return;
  }
  NSURLRequest *req = [NSURLRequest requestWithURL:target
                                       cachePolicy:NSURLRequestReloadIgnoringLocalCacheData
                                   timeoutInterval:10.0];
  [self.webView loadRequest:req];
}

- (void)handleWebContentTerminated:(NSURL *)currentURL {
  NSURL *target = matchesAppOrigin(currentURL) ? currentURL : self.lastERPURL;
  if (self.stopped || self.reloadedAfterTerminate || !matchesAppOrigin(target)) {
    return;
  }
  self.reloadedAfterTerminate = YES;
  self.targetURL = target;
  self.lastERPURL = target;
  [self loadTargetOnce];
}

- (void)fireScheduledRetry {
  [self.retryTimer invalidate];
  self.retryTimer = nil;
  if (self.stopped || !self.retrying || self.retriesRemaining <= 0) {
    self.retrying = NO;
    return;
  }
  self.retriesRemaining--;
  [self loadTargetOnce];
}

- (void)handleConnectionFailure:(NSURL *)target {
  if (self.stopped || !matchesAppOrigin(target)) {
    return;
  }
  self.targetURL = target;
  self.lastERPURL = target;
  if (!self.retrying) {
    self.retrying = YES;
    self.retriesRemaining = kObserpMaxRetries;
  } else if (self.retriesRemaining <= 0) {
    self.retrying = NO;
    return;
  }
  if (!self.retryTimer) {
    __block ObserpReconnectController *weakRef = self;
    self.retryTimer = [NSTimer scheduledTimerWithTimeInterval:kObserpRetryInterval
                                                     repeats:NO
                                                       block:^(NSTimer *t) {
      [weakRef fireScheduledRetry];
    }];
  }
}

@end

static ObserpReconnectController *controllerForWebView(id<ObserpReloadableWebView> webView) {
  if (!webView) {
    return nil;
  }
  ObserpReconnectController *ctrl = objc_getAssociatedObject(webView, &kReconnectAssocKey);
  if (!ctrl) {
    ctrl = [ObserpReconnectController new];
    ctrl.webView = webView;
    objc_setAssociatedObject(webView, &kReconnectAssocKey, ctrl, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
    [ctrl release];
  }
  return ctrl;
}

static void reconnectDidCommitNavigation(id self, SEL _cmd, WKWebView *webView, WKNavigation *navigation) {
  [controllerForWebView((id<ObserpReloadableWebView>)webView) recordCommittedURL:webView.URL];
}

// Bound once to the primary shell, never to a popup sharing its controller.
static BOOL printRequest(NSURL *url, BOOL mainFrame, id body) {
  return mainFrame && matchesAppOrigin(url) &&
    [@[@"/finance", @"/quotes", @"/close"] containsObject:url.path] &&
    [body isKindOfClass:[NSDictionary class]] && [body isEqual:@{@"action": @"printDocument"}];
}

// The bridge receives XML only. File names come from the verified link and paths from AppKit.
static NSData *etaxData(NSURL *url, BOOL mainFrame, id body) {
  if (!mainFrame || !matchesAppOrigin(url) || ![url.path isEqual:@"/finance"] ||
      ![body isKindOfClass:[NSString class]] || [body length] > 8 * 1024 * 1024) return nil;
  NSString *xml = body;
  NSString *header = @"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n";
  if (![xml hasPrefix:header] || [xml containsString:@"<!"] ||
      [xml rangeOfString:@"<?" options:0 range:NSMakeRange(header.length, xml.length-header.length)].location != NSNotFound) return nil;
  for (NSString *kind in @[@"TaxInvoice", @"Receipt"]) {
    NSString *root = [kind stringByAppendingString:@"_CrossIndustryInvoice"];
    NSString *start = [NSString stringWithFormat:@"%@<rsm:%@ xmlns:rsm=\"urn:etda:uncefact:data:standard:%@:2\"", header, root, root];
    if ([xml hasPrefix:start] && [xml hasSuffix:[NSString stringWithFormat:@"</rsm:%@>", root]]) {
      NSData *bytes = [xml dataUsingEncoding:NSUTF8StringEncoding];
      if (!bytes || bytes.length > 8 * 1024 * 1024) return nil;
      NSXMLParser *parser = [[[NSXMLParser alloc] initWithData:bytes] autorelease];
      return [parser parse] ? bytes : nil;
    }
  }
  return nil;
}

static NSString *etaxSHA256(NSData *bytes) {
  unsigned char digest[CC_SHA256_DIGEST_LENGTH];
  CC_SHA256(bytes.bytes, (CC_LONG)bytes.length, digest);
  NSMutableString *hex = [NSMutableString string];
  for (int i = 0; i < CC_SHA256_DIGEST_LENGTH; i++) [hex appendFormat:@"%02x", digest[i]];
  return hex;
}

static BOOL etaxPreview(id preview, NSString *hash) {
  if (![preview isKindOfClass:[NSDictionary class]] || ![hash isEqual:preview[@"hash"]]) return NO;
  NSString *name = preview[@"name"];
  NSString *pattern = [NSString stringWithFormat:@"\\Ae-(tax|receipt)-[0-9]{4}-[0-9]{2}-[0-9]{2}-%@-unsigned\\.xml\\z",
                       [hash substringToIndex:12]];
  return [name isKindOfClass:[NSString class]] && [name rangeOfString:pattern options:NSRegularExpressionSearch].location == 0;
}

static BOOL writeEtax(NSData *bytes, NSURL *file) {
  if (!file.isFileURL || file.host.length || ![file.pathExtension.lowercaseString isEqual:@"xml"]) return NO;
  NSURL *folder = file.URLByDeletingLastPathComponent.URLByResolvingSymlinksInPath;
  NSDictionary *flags = [folder resourceValuesForKeys:@[NSURLVolumeIsLocalKey, NSURLIsUbiquitousItemKey] error:nil];
  if (![flags[NSURLVolumeIsLocalKey] isEqual:@YES] || [flags[NSURLIsUbiquitousItemKey] isEqual:@YES]) return NO;
  // Publish the complete private file only if the chosen destination is still unused.
  NSURL *tmp = [folder URLByAppendingPathComponent:[@"." stringByAppendingString:NSUUID.UUID.UUIDString]];
  int fd = open(tmp.fileSystemRepresentation, O_WRONLY | O_CREAT | O_EXCL, 0600);
  if (fd < 0) return NO;
  BOOL complete = write(fd, bytes.bytes, bytes.length) == (ssize_t)bytes.length;
  if (close(fd) == 0 && complete && renamex_np(tmp.fileSystemRepresentation, file.fileSystemRepresentation, RENAME_EXCL) == 0) return YES;
  unlink(tmp.fileSystemRepresentation);
  return NO;
}

@interface ObserpDocumentPrinter : NSObject <WKScriptMessageHandler>
@property(nonatomic, assign) BOOL busy;
@end

@implementation ObserpDocumentPrinter
- (void)printOperationDidRun:(NSPrintOperation *)op success:(BOOL)success contextInfo:(void *)contextInfo {
  WKWebView *view = (WKWebView *)contextInfo;
  self.busy = NO;
  if (matchesAppOrigin(view.URL))
    [view evaluateJavaScript:@"window.dispatchEvent(new Event('afterprint'))" completionHandler:nil];
  [view release];
}

- (void)saveEtax:(NSData *)bytes from:(WKWebView *)view API_AVAILABLE(macos(11.0)) {
  self.busy = YES;
  NSURL *url = view.URL;
  NSString *hash = etaxSHA256(bytes);
  NSString *link = @"(() => { const a = document.querySelector('body > dialog.doc-window[open] details.etax[open] "
    @".etax-result > a[download][data-sha256][href^=\"blob:\"]'); return a && { name:a.download, hash:a.dataset.sha256 }; })()";
  NSString *check = [@"navigator.userActivation?.isActive === true && document.hasFocus() && " stringByAppendingString:link];
  [view evaluateJavaScript:check completionHandler:^(id preview, NSError *error) {
    if (error || !etaxPreview(preview, hash) || ![view.window isKeyWindow] || ![view.URL isEqual:url] || !matchesAppOrigin(url)) {
      self.busy = NO;
      return;
    }
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.nameFieldStringValue = preview[@"name"];
    panel.allowedContentTypes = @[UTTypeXML];
    panel.allowsOtherFileTypes = NO;
    panel.extensionHidden = NO;
    panel.message = @"เลือกชื่อไฟล์ XML ใหม่ในเครื่องนี้ · Save unsigned XML as a new local file";
    [panel beginSheetModalForWindow:view.window completionHandler:^(NSModalResponse response) {
      if (response != NSModalResponseOK || ![view.URL isEqual:url] || !matchesAppOrigin(url)) {
        self.busy = NO;
        return;
      }
      [view evaluateJavaScript:link completionHandler:^(id current, NSError *err) {
        self.busy = NO;
        if (!err && [preview isEqual:current] && [view.URL isEqual:url] && matchesAppOrigin(url) &&
            writeEtax(bytes, panel.URL)) return;
        if (view.window) {
          NSAlert *alert = [[[NSAlert alloc] init] autorelease];
          alert.messageText = @"บันทึก XML ไม่สำเร็จ · Could not save XML";
          alert.informativeText = @"ตรวจเอกสารและเลือกชื่อไฟล์ใหม่ในเครื่องนี้ · Check the document and choose a new local filename.";
          [alert beginSheetModalForWindow:view.window completionHandler:nil];
        }
      }];
    }];
  }];
}

- (void)userContentController:(WKUserContentController *)sender didReceiveScriptMessage:(WKScriptMessage *)message {
  WKWebView *view = message.webView;
  NSURL *url = view.URL;
  WKSecurityOrigin *origin = message.frameInfo.securityOrigin;
  if (self.busy || ![view.window isKeyWindow] || ![view.navigationDelegate isKindOfClass:objc_getClass("WailsContext")] ||
      ![origin.protocol isEqualToString:url.scheme] || ![origin.host isEqualToString:url.host] ||
      origin.port != effectivePort(url)) return;
  if ([message.name isEqual:@"obserpSaveEtax"]) {
    NSData *bytes = etaxData(url, message.frameInfo.isMainFrame, message.body);
    if (@available(macOS 11.0, *)) {
      if (bytes) [self saveEtax:bytes from:view];
    }
    return;
  }
  if (!printRequest(url, message.frameInfo.isMainFrame, message.body)) return;
  if (@available(macOS 11.0, *)) {
    self.busy = YES;
    NSString *check = @"navigator.userActivation?.isActive === true && document.hasFocus() && !!document.querySelector('body > dialog.doc-window[open]') && !!document.querySelector('body > #obserp-print[data-ready=true] > .doc-paper')";
    [view evaluateJavaScript:check completionHandler:^(id result, NSError *error) {
      if (!error && [result isEqual:@YES] && [view.window isKeyWindow] &&
          [view.URL isEqual:url] && matchesAppOrigin(view.URL)) {
        NSPrintInfo *info = [[NSPrintInfo.sharedPrintInfo copy] autorelease];
        info.paperSize = NSMakeSize(595.28, 841.89);
        info.leftMargin = info.rightMargin = info.topMargin = info.bottomMargin = 39.69;
        info.horizontalPagination = NSPrintingPaginationModeFit;
        info.verticallyCentered = NO;
        NSPrintOperation *job = [view printOperationWithPrintInfo:info];
        job.showsPrintPanel = YES;
        job.jobTitle = @"ObsERP";
        if (job) {
          [job runOperationModalForWindow:view.window delegate:self
                          didRunSelector:@selector(printOperationDidRun:success:contextInfo:)
                             contextInfo:[view retain]];
          return;
        }
      }
      self.busy = NO;
      if ([view.URL isEqual:url] && matchesAppOrigin(view.URL))
        [view evaluateJavaScript:@"window.dispatchEvent(new Event('afterprint'))" completionHandler:nil];
    }];
  }
}
@end

static void installDocumentPrinter(WKWebView *view) {
  static char key;
  if (!matchesAppOrigin(view.URL)) return;
  WKUserContentController *controller = view.configuration.userContentController;
  if (!controller || objc_getAssociatedObject(controller, &key)) return;
  ObserpDocumentPrinter *printer = [ObserpDocumentPrinter new];
  [controller addScriptMessageHandler:printer name:@"obserpPrint"];
  if (@available(macOS 11.0, *)) [controller addScriptMessageHandler:printer name:@"obserpSaveEtax"];
  [printer release];
  objc_setAssociatedObject(controller, &key, @YES, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
}

static void reconnectDidFinishNavigation(id self, SEL _cmd, WKWebView *webView, WKNavigation *navigation) {
  installDocumentPrinter(webView);
  [controllerForWebView((id<ObserpReloadableWebView>)webView) finishNavigation:webView.URL];
  if (gOrigDidFinishNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *))gOrigDidFinishNav)(self, _cmd, webView, navigation);
  }
}

static void reconnectDidFailProvisional(id self, SEL _cmd, WKWebView *webView, WKNavigation *navigation, NSError *error) {
  NSURL *target = connectionFailureTarget(error, (id<ObserpReloadableWebView>)webView);
  if (target) {
    [controllerForWebView((id<ObserpReloadableWebView>)webView) handleConnectionFailure:target];
  }
}

static void reconnectDidFail(id self, SEL _cmd, WKWebView *webView, WKNavigation *navigation, NSError *error) {
  NSURL *target = connectionFailureTarget(error, (id<ObserpReloadableWebView>)webView);
  if (target) {
    [controllerForWebView((id<ObserpReloadableWebView>)webView) handleConnectionFailure:target];
  }
}

static void reconnectWebContentTerminated(id self, SEL _cmd, WKWebView *webView) {
  [controllerForWebView((id<ObserpReloadableWebView>)webView) handleWebContentTerminated:webView.URL];
}

int obserpInstallReconnect(void) {
  Class context = objc_getClass("WailsContext");
  if (context == Nil) {
    return 0;
  }
  Method finishMethod = class_getInstanceMethod(context, @selector(webView:didFinishNavigation:));
  if (finishMethod) {
    IMP prev = method_setImplementation(finishMethod, (IMP)reconnectDidFinishNavigation);
    if (prev != (IMP)reconnectDidFinishNavigation) {
      gOrigDidFinishNav = prev;
    }
  } else if (!class_addMethod(context, @selector(webView:didFinishNavigation:), (IMP)reconnectDidFinishNavigation, "v@:@@")) {
    return 0;
  }
  BOOL ok = class_addMethod(context, @selector(webView:didCommitNavigation:), (IMP)reconnectDidCommitNavigation, "v@:@@") &&
            class_addMethod(context, @selector(webView:didFailProvisionalNavigation:withError:), (IMP)reconnectDidFailProvisional, "v@:@@@") &&
            class_addMethod(context, @selector(webView:didFailNavigation:withError:), (IMP)reconnectDidFail, "v@:@@@") &&
            class_addMethod(context, @selector(webViewWebContentProcessDidTerminate:), (IMP)reconnectWebContentTerminated, "v@:@");
  return ok ? 1 : 0;
}

#ifdef OBSERP_RECONNECT_SELFTEST
#include <assert.h>

@interface WailsContext : NSObject
@end
@implementation WailsContext
- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {}
@end

@interface FakeWebView : NSObject <ObserpReloadableWebView>
@property(nonatomic, copy) NSURL *URL;
@property(nonatomic, retain) NSURLRequest *lastRequest;
@property(nonatomic, assign) int loadCount;
@end

@implementation FakeWebView
- (void)dealloc {
  [_URL release];
  [_lastRequest release];
  [super dealloc];
}
- (WKNavigation *)loadRequest:(NSURLRequest *)request {
  self.lastRequest = request;
  self.loadCount++;
  return nil;
}
@end

int main(void) {
  @autoreleasepool {
    assert(obserpInstallReconnect() == 1);
    assert(obserpInstallReconnect() == 0);

    NSURL *appURL = [NSURL URLWithString:@"http://127.0.0.1:3199/finance"];
    NSURL *otherPortURL = [NSURL URLWithString:@"http://127.0.0.1:11434/"];
    NSURL *viteURL = [NSURL URLWithString:@"http://127.0.0.1:5173/"];

    // Before the shell opens its target origin, nothing retries.
    NSError *errUnset = [NSError errorWithDomain:NSURLErrorDomain
                                            code:NSURLErrorCannotConnectToHost
                                        userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    assert(connectionFailureTarget(errUnset, nil) == nil);

    obserpSetReconnectTarget("http://127.0.0.1:3199/auth/bootstrap?token=1");

    NSDictionary *print = @{@"action": @"printDocument"};
    assert(printRequest(appURL, YES, print));
    assert(printRequest([NSURL URLWithString:@"http://127.0.0.1:3199/close?book=gl"], YES, print));
    assert(!printRequest(appURL, NO, print));
    assert(!printRequest([NSURL URLWithString:@"http://127.0.0.1:3199/ai"], YES, print));
    assert(!printRequest([NSURL URLWithString:@"http://127.0.0.1:3201/finance"], YES, print));
    assert(!printRequest(appURL, YES, (@{@"action":@"printDocument", @"html":@"invalid"})));

    NSString *xml = @"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
      @"<rsm:TaxInvoice_CrossIndustryInvoice xmlns:rsm=\"urn:etda:uncefact:data:standard:TaxInvoice_CrossIndustryInvoice:2\">ทดสอบ</rsm:TaxInvoice_CrossIndustryInvoice>";
    NSData *bytes = etaxData(appURL, YES, xml);
    assert([bytes isEqual:[xml dataUsingEncoding:NSUTF8StringEncoding]]);
    assert(etaxData(appURL, YES, [xml stringByReplacingOccurrencesOfString:@"TaxInvoice" withString:@"Receipt"]));
    assert(!etaxData(appURL, NO, xml));
    assert(!etaxData(otherPortURL, YES, xml));
    assert(!etaxData([NSURL URLWithString:@"http://127.0.0.1:3199/quotes"], YES, xml));
    assert(!etaxData(appURL, YES, @{@"path": @"bad.xml"}));
    assert(!etaxData(appURL, YES, [xml stringByReplacingOccurrencesOfString:@"TaxInvoice" withString:@"Other"]));
    for (NSString *bad in @[@"<!DOCTYPE test>", @"<?xml-stylesheet?>", @"<unclosed>"]) {
      NSString *invalid = [xml stringByReplacingOccurrencesOfString:@"ทดสอบ" withString:bad];
      assert(!etaxData(appURL, YES, invalid));
    }
    NSString *hash = etaxSHA256(bytes);
    assert([hash isEqual:@"89c08182814175f527caf142daec96e40d964ce4ee3ed45f516818afeca547e6"]);
    NSString *name = @"e-tax-2026-12-20-89c081828141-unsigned.xml";
    NSDictionary *preview = @{@"name":name, @"hash":hash};
    assert(etaxPreview(preview, hash));
    assert(!etaxPreview(preview, [hash stringByAppendingString:@"0"]));
    assert(!etaxPreview(@NO, hash));
    for (NSString *bad in @[[@"../" stringByAppendingString:name], [name stringByAppendingString:@".exe"],
                            @"e-tax-2026-12-20-000000000000-unsigned.xml"]) {
      assert(!etaxPreview(@{@"name":bad, @"hash":hash}, hash));
    }
    NSURL *file = [NSURL fileURLWithPath:[NSTemporaryDirectory() stringByAppendingPathComponent:NSUUID.UUID.UUIDString]];
    assert(!writeEtax(bytes,file));
    assert(!writeEtax(bytes,[NSURL URLWithString:@"https://example.com/file.xml"]));
    file = [file URLByAppendingPathExtension:@"xml"];
    assert(writeEtax(bytes,file));
    assert([[[NSFileManager defaultManager] attributesOfItemAtPath:file.path error:nil] filePosixPermissions] == 0600);
    assert(!writeEtax([NSData data],file));
    assert([[NSData dataWithContentsOfURL:file] isEqual:bytes]);
    assert([[NSFileManager defaultManager] removeItemAtURL:file error:nil]);

    // Any path on the exact app origin is accepted; other ports/hosts/schemes are refused.
    for (NSString *raw in @[@"http://127.0.0.1:3199/", @"http://127.0.0.1:3199/finance", @"http://127.0.0.1:3199/hospital?x=1"]) {
      assert(matchesAppOrigin([NSURL URLWithString:raw]) == YES);
    }
    for (NSString *raw in @[@"http://127.0.0.1:11434/", @"http://127.0.0.1:5173/", @"http://127.0.0.1:3100/",
                            @"https://127.0.0.1:3199/", @"http://localhost:3199/", @"http://[::1]:3199/",
                            @"wails://wails/", @"https://example.com/", @"http://user@127.0.0.1:3199/"]) {
      assert(matchesAppOrigin([NSURL URLWithString:raw]) == NO);
    }

    // Explicit -1004 on another loopback port must not retry.
    FakeWebView *fw = [FakeWebView new];
    ObserpReconnectController *ctrl = controllerForWebView(fw);
    for (NSURL *other in @[otherPortURL, viteURL]) {
      NSError *otherErr = [NSError errorWithDomain:NSURLErrorDomain
                                              code:NSURLErrorCannotConnectToHost
                                          userInfo:@{NSURLErrorFailingURLErrorKey: other}];
      assert(connectionFailureTarget(otherErr, nil) == nil);
      reconnectDidFailProvisional(nil, nil, (WKWebView *)fw, nil, otherErr);
      assert(ctrl.retrying == NO);
      assert(ctrl.retryTimer == nil);
      assert(fw.loadCount == 0);
    }

    NSError *cancelled = [NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorCancelled userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    assert(connectionFailureTarget(cancelled, nil) == nil);

    NSError *dnsErr = [NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorCannotFindHost userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    assert(connectionFailureTarget(dnsErr, nil) == nil);

    NSError *wkPolicy = [NSError errorWithDomain:@"WebKitErrorDomain" code:102 userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    assert(connectionFailureTarget(wkPolicy, nil) == nil);

    NSError *err1004 = [NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorCannotConnectToHost userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    assert([connectionFailureTarget(err1004, nil).absoluteString isEqualToString:@"http://127.0.0.1:3199/finance"]);

    fw.URL = appURL;
    [ctrl finishNavigation:appURL];
    fw.URL = nil; // WebContent termination clears webView.URL

    // WebContent termination reloads once even after webView.URL drops to nil.
    [ctrl handleWebContentTerminated:fw.URL];
    assert(fw.loadCount == 1);
    assert([fw.lastRequest.URL.absoluteString isEqualToString:@"http://127.0.0.1:3199/finance"]);

    // Second immediate termination before finishNavigation must not loop.
    [ctrl handleWebContentTerminated:nil];
    assert(fw.loadCount == 1);

    // Recovery resets the one-shot termination guard.
    fw.URL = appURL;
    [ctrl finishNavigation:appURL];
    [ctrl handleWebContentTerminated:appURL];
    assert(fw.loadCount == 2);

    // -1005 / -1004 failure retries once per second for at most 60 tries, then stops.
    fw.loadCount = 0;
    [ctrl finishNavigation:appURL];
    NSError *err1005 = [NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorNetworkConnectionLost userInfo:@{NSURLErrorFailingURLErrorKey: appURL}];
    NSURL *failTarget = connectionFailureTarget(err1005, fw);
    assert(failTarget != nil);
    [ctrl handleConnectionFailure:failTarget];
    assert(ctrl.retrying == YES);
    assert(ctrl.retriesRemaining == 60);
    assert(ctrl.retryTimer != nil);

    for (int i = 0; i < 65; i++) {
      if (ctrl.retryTimer) {
        [ctrl fireScheduledRetry];
        NSURL *retryTarget = connectionFailureTarget(err1004, fw);
        [ctrl handleConnectionFailure:retryTarget];
      }
    }
    assert(fw.loadCount == 60);
    assert(ctrl.retrying == NO);
    assert(ctrl.retryTimer == nil);

    // Early recovery clears retrying and timer.
    fw.loadCount = 0;
    [ctrl handleConnectionFailure:appURL];
    [ctrl fireScheduledRetry];
    assert(fw.loadCount == 1);
    [ctrl handleConnectionFailure:appURL];
    assert(ctrl.retryTimer != nil);
    [ctrl finishNavigation:appURL];
    assert(ctrl.retrying == NO);
    assert(ctrl.retriesRemaining == 0);
    assert(ctrl.retryTimer == nil);

    [fw release];
    puts("ok");
    return 0;
  }
}
#endif
