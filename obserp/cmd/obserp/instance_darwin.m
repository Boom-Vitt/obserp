//go:build desktop && darwin

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <notify.h>
#include <sys/stat.h>
#include <unistd.h>

// Wails' AppDelegate owns the ERP window even when it is hidden or minimised.
@protocol ObserpWindowDelegate
@property(readonly) NSWindow *mainWindow;
@end

// The page refits its 3D home when the window comes back (Dock click, second launch), so no saved zoom shows.
static void announceShown(NSView *view) {
    if ([view isKindOfClass:[WKWebView class]]) {
        [(WKWebView *)view evaluateJavaScript:@"window.dispatchEvent(new Event('obserp:app-shown'))" completionHandler:nil];
        return;
    }
    for (NSView *child in view.subviews) announceShown(child);
}

static void showERPWindow(void) {
    id delegate = NSApp.delegate;
    if (![delegate respondsToSelector:@selector(mainWindow)]) return;
    NSWindow *window = [(id<ObserpWindowDelegate>)delegate mainWindow];
    [NSApp unhide:nil];
    if (window.isMiniaturized) [window deminiaturize:nil];
    [window makeKeyAndOrderFront:nil];
    NSWindow *modal = NSApp.modalWindow ?: window.attachedSheet;
    if (modal) [modal makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
    announceShown(window.contentView);
}

// Normal Finder/Dock reopen does not necessarily start a second process.
static BOOL reopen(id self, SEL cmd, NSApplication *app, BOOL visible) {
    showERPWindow();
    return NO;
}

int obserpClaimGUIInstance(void) {
    @autoreleasepool {
        NSString *identity = NSBundle.mainBundle.bundleIdentifier ?: @"ai.boombignose.harness";
        NSCharacterSet *invalid = [[NSCharacterSet characterSetWithCharactersInString:
            @"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-"] invertedSet];
        if (!identity.length || [identity rangeOfCharacterFromSet:invalid].location != NSNotFound) return -EINVAL;
        char dir[PATH_MAX];
        size_t len = confstr(_CS_DARWIN_USER_TEMP_DIR, dir, sizeof dir);
        if (!len || len > sizeof dir) return -ENOENT;
        NSString *name = [NSString stringWithFormat:@"user.uid.%u.%@.obserp-reopen", getuid(), identity];
        NSString *path = [[NSString stringWithUTF8String:dir] stringByAppendingPathComponent:
            [name stringByAppendingString:@".lock"]];
        // Keep the close-on-exec descriptor to process exit. Never unlink a live lock inode.
        int fd = open(path.fileSystemRepresentation, O_CREAT | O_RDWR | O_EXLOCK | O_NONBLOCK | O_CLOEXEC | O_NOFOLLOW, 0600);
        if (fd < 0) {
            if (errno != EWOULDBLOCK) return -errno;
            return notify_post(name.UTF8String) == NOTIFY_STATUS_OK ? 0 : -EIO;
        }
        struct stat st;
        if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid != getuid() || (st.st_mode & 0077)) {
            close(fd);
            return -EACCES;
        }
        int token;
        uint32_t status = notify_register_dispatch(name.UTF8String, &token, dispatch_get_main_queue(), ^(int t) {
            showERPWindow();
        });
        if (status != NOTIFY_STATUS_OK) {
            close(fd);
            return -EIO;
        }
        Class delegate = objc_getClass("AppDelegate");
        SEL selector = @selector(applicationShouldHandleReopen:hasVisibleWindows:);
        if (delegate) class_addMethod(delegate, selector, (IMP)reopen,
            protocol_getMethodDescription(@protocol(NSApplicationDelegate), selector, NO, YES).types);
        return 1;
    }
}
