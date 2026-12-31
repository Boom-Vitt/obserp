//go:build desktop && darwin && obserp_test_hidden

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <pthread.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/time.h>
#include <unistd.h>

@protocol ObserpHiddenAppDelegateProto
@property(readonly) NSWindow *mainWindow;
@end

static pthread_mutex_t gLogMu = PTHREAD_MUTEX_INITIALIZER;
static const char *gLogPath = NULL;
static const char *gCmdDir = NULL;
static NSWindow *gMainWin = nil;
static WKWebView *gWebView = nil;
static BOOL gInstalled = NO;

static IMP gOrigDidStartNav = NULL;
static IMP gOrigDidCommitNav = NULL;
static IMP gOrigDidFinishNav = NULL;
static IMP gOrigDidFailProvNav = NULL;
static IMP gOrigDidFailNav = NULL;
static IMP gOrigWebTerminate = NULL;

static void diagLog(const char *fmt, ...) {
  if (!gLogPath || !gLogPath[0]) return;
  struct timeval tv;
  gettimeofday(&tv, NULL);
  char buf[4096];
  va_list ap;
  va_start(ap, fmt);
  vsnprintf(buf, sizeof(buf), fmt, ap);
  va_end(ap);
  pthread_mutex_lock(&gLogMu);
  FILE *f = fopen(gLogPath, "a");
  if (f) {
    fprintf(f, "%ld.%03d %s\n", (long)tv.tv_sec, (int)(tv.tv_usec / 1000), buf);
    fclose(f);
  }
  pthread_mutex_unlock(&gLogMu);
}

static void hideWindow(NSWindow *w) {
  if (!w) return;
  [w setAlphaValue:0.0];
  [w setSharingType:NSWindowSharingNone];
  [w setIgnoresMouseEvents:YES];
  [w setFrameOrigin:NSMakePoint(-16000.0, -16000.0)];
  [w orderOut:nil];
}

static void resolveHandles(void) {
  if (!gMainWin && NSApp && NSApp.delegate &&
      [NSApp.delegate respondsToSelector:@selector(mainWindow)]) {
    gMainWin = [(id<ObserpHiddenAppDelegateProto>)NSApp.delegate mainWindow];
  }
  if (!gWebView && gMainWin && gMainWin.contentView) {
    for (NSView *sub in gMainWin.contentView.subviews) {
      if ([sub isKindOfClass:[WKWebView class]]) {
        gWebView = (WKWebView *)sub;
        break;
      }
    }
  }
}

static const char *overlayState(void) {
  resolveHandles();
  if (!gMainWin || !gMainWin.contentView) return "none";
  for (NSView *sub in gMainWin.contentView.subviews) {
    if ([sub.accessibilityIdentifier isEqualToString:@"obserp-reconnecting"]) {
      return sub.isHidden ? "hidden" : "visible";
    }
  }
  return "none";
}

static void hiddenMakeKeyAndOrderFront(id self, SEL _cmd, id sender) {
  hideWindow((NSWindow *)self);
}

static void hiddenOrderFront(id self, SEL _cmd, id sender) {
  hideWindow((NSWindow *)self);
}

static void hiddenOrderFrontRegardless(id self, SEL _cmd) {
  hideWindow((NSWindow *)self);
}

static void hiddenWillFinishLaunching(id self, SEL _cmd, NSNotification *note) {
  [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
  if ([self respondsToSelector:@selector(mainWindow)]) {
    NSWindow *w = [(id<ObserpHiddenAppDelegateProto>)self mainWindow];
    gMainWin = w;
    hideWindow(w);
  }
  diagLog("APP willFinishLaunching vis=%d pol=%ld",
          gMainWin ? (int)gMainWin.isVisible : -1,
          (long)[NSApp activationPolicy]);
}

static void hiddenDidFinishLaunching(id self, SEL _cmd, NSNotification *note) {
  [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
  if ([self respondsToSelector:@selector(mainWindow)]) {
    NSWindow *w = [(id<ObserpHiddenAppDelegateProto>)self mainWindow];
    gMainWin = w;
    hideWindow(w);
  }
  diagLog("APP didFinishLaunching vis=%d pol=%ld",
          gMainWin ? (int)gMainWin.isVisible : -1,
          (long)[NSApp activationPolicy]);
}

static NSString *failingURLString(NSError *error) {
  if (!error) return @"";
  id u = error.userInfo[NSURLErrorFailingURLErrorKey];
  if ([u isKindOfClass:[NSURL class]]) {
    return [(NSURL *)u absoluteString] ?: @"";
  }
  id s = error.userInfo[@"NSErrorFailingURLStringKey"];
  if ([s isKindOfClass:[NSString class]]) {
    return (NSString *)s;
  }
  return @"";
}

static void diagDidStartProvisionalNav(id self, SEL _cmd, WKWebView *webView, WKNavigation *nav) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  diagLog("NAV didStartProvisionalNavigation url=%s", u);
  if (gOrigDidStartNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *))gOrigDidStartNav)(self, _cmd, webView, nav);
  }
}

static void diagDidCommitNav(id self, SEL _cmd, WKWebView *webView, WKNavigation *nav) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  diagLog("NAV didCommitNavigation url=%s", u);
  if (gOrigDidCommitNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *))gOrigDidCommitNav)(self, _cmd, webView, nav);
  }
}

static void diagDidFinishNav(id self, SEL _cmd, WKWebView *webView, WKNavigation *nav) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  diagLog("NAV didFinishNavigation url=%s overlay=%s", u, overlayState());
  if (gOrigDidFinishNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *))gOrigDidFinishNav)(self, _cmd, webView, nav);
  }
}

static void diagDidFailProvisionalNav(id self, SEL _cmd, WKWebView *webView, WKNavigation *nav, NSError *error) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  const char *fu = failingURLString(error).UTF8String;
  const char *dom = error ? error.domain.UTF8String : "<nil>";
  long code = error ? (long)error.code : 0;
  const char *desc = error ? error.localizedDescription.UTF8String : "";
  diagLog("NAV didFailProvisionalNavigation domain=%s code=%ld failingURL=%s webViewURL=%s desc=%s",
          dom, code, fu, u, desc);
  if (gOrigDidFailProvNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *, NSError *))gOrigDidFailProvNav)(self, _cmd, webView, nav, error);
  }
}

static void diagDidFailNav(id self, SEL _cmd, WKWebView *webView, WKNavigation *nav, NSError *error) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  const char *fu = failingURLString(error).UTF8String;
  const char *dom = error ? error.domain.UTF8String : "<nil>";
  long code = error ? (long)error.code : 0;
  const char *desc = error ? error.localizedDescription.UTF8String : "";
  diagLog("NAV didFailNavigation domain=%s code=%ld failingURL=%s webViewURL=%s desc=%s",
          dom, code, fu, u, desc);
  if (gOrigDidFailNav) {
    ((void (*)(id, SEL, WKWebView *, WKNavigation *, NSError *))gOrigDidFailNav)(self, _cmd, webView, nav, error);
  }
}

static void diagWebContentTerminate(id self, SEL _cmd, WKWebView *webView) {
  gWebView = webView;
  if (webView.window) gMainWin = webView.window;
  const char *u = webView.URL ? webView.URL.absoluteString.UTF8String : "<nil>";
  diagLog("NAV webViewWebContentProcessDidTerminate url=%s", u);
  if (gOrigWebTerminate) {
    ((void (*)(id, SEL, WKWebView *))gOrigWebTerminate)(self, _cmd, webView);
  }
}

static void hookOrAddMethod(Class cls, SEL sel, IMP newImp, IMP *origOut, const char *types) {
  if (!cls) return;
  Method m = class_getInstanceMethod(cls, sel);
  if (m && method_getImplementation(m) != newImp) {
    IMP prev = method_setImplementation(m, newImp);
    if (origOut) *origOut = prev;
  } else if (!m) {
    class_addMethod(cls, sel, newImp, types);
  }
}

static NSString *readAndConsumeCmd(const char *name) {
  if (!gCmdDir || !gCmdDir[0]) return nil;
  NSString *dir = [NSString stringWithUTF8String:gCmdDir];
  NSString *path = [dir stringByAppendingPathComponent:[NSString stringWithUTF8String:name]];
  if (![[NSFileManager defaultManager] fileExistsAtPath:path]) return nil;
  NSString *body = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
  [[NSFileManager defaultManager] removeItemAtPath:path error:nil];
  return body ?: @"";
}

static void handleCommands(void) {
  resolveHandles();
  NSString *reloadCmd = readAndConsumeCmd("reload.cmd");
  if (reloadCmd != nil) {
    if (gWebView) {
      [gWebView reload];
      diagLog("CMD reload triggered");
    } else {
      diagLog("CMD reload no_webview");
    }
  }
  NSString *jsCmd = readAndConsumeCmd("js.cmd");
  if (jsCmd != nil && jsCmd.length > 0) {
    if (gWebView) {
      [gWebView evaluateJavaScript:jsCmd completionHandler:^(id res, NSError *err) {
        if (err) {
          diagLog("CMD js err=%s", err.localizedDescription.UTF8String);
        } else {
          diagLog("CMD js ok");
        }
      }];
    } else {
      diagLog("CMD js no_webview");
    }
  }
  NSString *snapPath = readAndConsumeCmd("snap.cmd");
  if (snapPath != nil) {
    NSString *trimmed = [snapPath stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (!trimmed.length || !gWebView) {
      diagLog("SNAP skip hasPath=%d hasWV=%d", (int)(trimmed.length > 0), (int)(gWebView != nil));
    } else {
      NSString *outCopy = [trimmed copy];
      [gWebView layoutSubtreeIfNeeded];
      [gWebView takeSnapshotWithConfiguration:nil completionHandler:^(NSImage *img, NSError *err) {
        if (err || !img) {
          diagLog("SNAP err=%s path=%s", err ? err.localizedDescription.UTF8String : "nil_img", outCopy.UTF8String);
        } else {
          NSRect rect = NSMakeRect(0, 0, img.size.width, img.size.height);
          CGImageRef cg = [img CGImageForProposedRect:&rect context:nil hints:nil];
          if (cg) {
            NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cg];
            NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            [rep release];
            if (png) {
              [png writeToFile:outCopy atomically:YES];
              [[NSData data] writeToFile:[outCopy stringByAppendingString:@".done"] atomically:YES];
              diagLog("SNAP ok w=%.0f h=%.0f bytes=%lu path=%s",
                      img.size.width, img.size.height, (unsigned long)png.length, outCopy.UTF8String);
            } else {
              diagLog("SNAP png_failed path=%s", outCopy.UTF8String);
            }
          } else {
            diagLog("SNAP cg_failed path=%s", outCopy.UTF8String);
          }
        }
        [outCopy release];
      }];
    }
  }
}

static void startTimer(void) {
  static int ticks = 0;
  static BOOL jsInFlight = NO;
  [NSTimer scheduledTimerWithTimeInterval:0.5 repeats:YES block:^(NSTimer *timer) {
    ticks++;
    handleCommands();
    if (!gLogPath || !gLogPath[0] || (ticks % 2) != 0) return;
    resolveHandles();
    int vis = gMainWin ? (int)gMainWin.isVisible : -1;
    long pol = NSApp ? (long)[NSApp activationPolicy] : -1;
    const char *ov = overlayState();
    if (!gWebView) {
      diagLog("POLL vis=%d pol=%ld loading=0 url=<nil> overlay=%s dom=null", vis, pol, ov);
      return;
    }
    if (jsInFlight) return;
    jsInFlight = YES;
    NSString *probe = @"(function(){try{var b=document.body;var t=(b&&b.innerText||'').replace(/\\s+/g,' ').trim();return JSON.stringify({href:location.href,ready:document.readyState,theme:document.documentElement.dataset.theme||'',bg:b?getComputedStyle(b).backgroundColor:'',textLen:t.length,sample:t.slice(0,120),alerts:Array.from(document.querySelectorAll('[role=alert]')).map(function(e){return e.textContent;}).join('|')});}catch(e){return JSON.stringify({err:String(e)});}})()";
    [gWebView evaluateJavaScript:probe completionHandler:^(id result, NSError *error) {
      jsInFlight = NO;
      int curVis = gMainWin ? (int)gMainWin.isVisible : -1;
      long curPol = NSApp ? (long)[NSApp activationPolicy] : -1;
      int loading = gWebView ? (int)gWebView.isLoading : 0;
      const char *url = (gWebView && gWebView.URL) ? gWebView.URL.absoluteString.UTF8String : "<nil>";
      const char *dom = [result isKindOfClass:[NSString class]] ? [(NSString *)result UTF8String] : (error ? error.localizedDescription.UTF8String : "<nil>");
      diagLog("POLL vis=%d pol=%ld loading=%d url=%s overlay=%s dom=%s",
              curVis, curPol, loading, url, overlayState(), dom);
    }];
  }];
}

int obserpInstallHiddenTestWindow(void) {
  if (gInstalled) return 1;
  gInstalled = YES;

  const char *lp = getenv("OBSERP_DIAG_LOG");
  if (lp && lp[0]) gLogPath = strdup(lp);
  const char *cd = getenv("OBSERP_DIAG_CMD_DIR");
  if (cd && cd[0]) gCmdDir = strdup(cd);

  Class winCls = objc_getClass("WailsWindow");
  if (winCls) {
    hookOrAddMethod(winCls, @selector(makeKeyAndOrderFront:), (IMP)hiddenMakeKeyAndOrderFront, NULL, "v@:@");
    hookOrAddMethod(winCls, @selector(orderFront:), (IMP)hiddenOrderFront, NULL, "v@:@");
    hookOrAddMethod(winCls, @selector(orderFrontRegardless), (IMP)hiddenOrderFrontRegardless, NULL, "v@:");
  }

  Class appDel = objc_getClass("AppDelegate");
  if (appDel) {
    hookOrAddMethod(appDel, @selector(applicationWillFinishLaunching:), (IMP)hiddenWillFinishLaunching, NULL, "v@:@");
    hookOrAddMethod(appDel, @selector(applicationDidFinishLaunching:), (IMP)hiddenDidFinishLaunching, NULL, "v@:@");
  }

  Class ctx = objc_getClass("WailsContext");
  if (ctx && ((gLogPath && gLogPath[0]) || (gCmdDir && gCmdDir[0]))) {
    hookOrAddMethod(ctx, @selector(webView:didStartProvisionalNavigation:), (IMP)diagDidStartProvisionalNav, &gOrigDidStartNav, "v@:@@");
    hookOrAddMethod(ctx, @selector(webView:didCommitNavigation:), (IMP)diagDidCommitNav, &gOrigDidCommitNav, "v@:@@");
    hookOrAddMethod(ctx, @selector(webView:didFinishNavigation:), (IMP)diagDidFinishNav, &gOrigDidFinishNav, "v@:@@");
    hookOrAddMethod(ctx, @selector(webView:didFailProvisionalNavigation:withError:), (IMP)diagDidFailProvisionalNav, &gOrigDidFailProvNav, "v@:@@@");
    hookOrAddMethod(ctx, @selector(webView:didFailNavigation:withError:), (IMP)diagDidFailNav, &gOrigDidFailNav, "v@:@@@");
    hookOrAddMethod(ctx, @selector(webViewWebContentProcessDidTerminate:), (IMP)diagWebContentTerminate, &gOrigWebTerminate, "v@:@");
  }

  diagLog("INIT obserpInstallHiddenTestWindow pid=%d winCls=%d appDel=%d ctx=%d",
          (int)getpid(), winCls != Nil, appDel != Nil, ctx != Nil);

  dispatch_async(dispatch_get_main_queue(), ^{
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    resolveHandles();
    hideWindow(gMainWin);
    if ((gLogPath && gLogPath[0]) || (gCmdDir && gCmdDir[0])) {
      startTimer();
    }
  });
  return 1;
}
