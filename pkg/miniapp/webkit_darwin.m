// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include "_cgo_export.h"

// All ownership, including removal of message handlers and observers,
// stays on the main queue. Commands queued after close find no view.
@interface KGWebHost : NSObject <WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, NSWindowDelegate>
@property uintptr_t key;
@property(nonatomic, strong) NSWindow *window;
@property(nonatomic, strong) WKWebView *web;
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, WKFrameInfo *> *frames;
@property uint64_t serial;
@property(nonatomic, copy) NSString *profile;
- (void)finish;
- (void)show:(BOOL)visible;
@end

static NSMutableDictionary<NSNumber *, KGWebHost *> *hosts;

static BOOL webURL(NSURL *url) {
    NSString *scheme = url.scheme.lowercaseString;
    return url.host.length && ([scheme isEqual:@"https"] || [scheme isEqual:@"http"]);
}

@implementation KGWebHost
- (void)show:(BOOL)visible {
    WKWebView *web = self.web;
    if (!visible) {
        NSResponder *responder = web.window.firstResponder;
        if ([responder isKindOfClass:NSView.class] && [(NSView *)responder isDescendantOf:web]) {
            [web.window makeFirstResponder:web.superview];
        }
    }
    web.hidden = !visible;
}

- (void)finish {
    uintptr_t key = self.key;
    if (!key) return;
    self.key = 0;
    self.window.delegate = nil;
    self.web.navigationDelegate = nil;
    self.web.UIDelegate = nil;
    for (NSString *path in @[@"URL", @"canGoBack", @"canGoForward", @"title"]) {
        [self.web removeObserver:self forKeyPath:path];
    }
    [self.web.configuration.userContentController removeScriptMessageHandlerForName:@"telegram"];
    [self.web stopLoading];
    if (!self.window) [self show:NO];
    [self.web removeFromSuperview];
    [self.window close];
    [hosts removeObjectForKey:@(key)];
    kgStopped(key);
}

- (void)windowWillClose:(NSNotification *)note {
    self.window = nil;
    [self finish];
}

- (void)webViewDidClose:(WKWebView *)web {
    if (self.window) [self finish];
}

- (void)report:(BOOL)committed {
    WKWebView *web = self.web;
    if (self.key && web.URL) {
        kgPage(self.key, (char *)web.URL.absoluteString.UTF8String, web.canGoBack, web.canGoForward, committed);
    }
}

- (void)observeValueForKeyPath:(NSString *)path ofObject:(id)object
                        change:(NSDictionary *)change context:(void *)context {
    if ([path isEqual:@"title"]) {
        self.window.title = self.web.title.length ? self.web.title : @"KomaruGram";
    } else {
        [self report:NO];
    }
}

- (void)webView:(WKWebView *)web didCommitNavigation:(WKNavigation *)navigation {
    [self.frames removeAllObjects];
    [self report:YES];
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)nav withError:(NSError *)error {
    if (!self.key || error.code == NSURLErrorCancelled || web.backForwardList.currentItem) return;
    // Leave navigation away from a working page recoverable. An initial
    // failure has no page to go back to and must not leave a blank panel.
    kgFailed(self.key, (char *)error.localizedDescription.UTF8String);
    if (self.window) {
        NSAlert *alert = [NSAlert alertWithError:error];
        [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
            [self finish];
        }];
    } else {
        [self finish];
    }
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)web {
    if (!self.key) return;
    kgFailed(self.key, "WebKit content process terminated");
    [self finish];
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action
                                                decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    if (!self.key) { decide(WKNavigationActionPolicyCancel); return; }
    NSURL *url = action.request.URL;
    if (!action.targetFrame) {
        decide(WKNavigationActionPolicyCancel);
        if (self.window) kgAsk(self.key, (char *)url.absoluteString.UTF8String);
        else if (webURL(url)) [web loadRequest:action.request];
        return;
    }
    // No implicit launches of native applications or access to local files.
    BOOL allow = webURL(url) || [url.absoluteString isEqual:@"about:blank"];
    if (!action.targetFrame.mainFrame && [@[@"about", @"data", @"blob"] containsObject:url.scheme]) allow = YES;
    if (!allow && action.targetFrame.mainFrame && self.window &&
        [@[@"tg", @"ton", @"tc"] containsObject:url.scheme.lowercaseString]) {
        kgAsk(self.key, (char *)url.absoluteString.UTF8String);
    }
    decide(allow ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)userContentController:(WKUserContentController *)controller
      didReceiveScriptMessage:(WKScriptMessage *)message {
    if (!self.key || ![message.body isKindOfClass:NSString.class]) return;
    WKSecurityOrigin *origin = message.frameInfo.securityOrigin;
    NSString *source = [NSString stringWithFormat:@"%@://%@", origin.protocol, origin.host];
    if (origin.port) source = [source stringByAppendingFormat:@":%ld", (long)origin.port];
    if (!webURL([NSURL URLWithString:source])) return;
    // Keep a bounded set of frame handles for replies to login requests.
    uint64_t frame = ++_serial;
    self.frames[@(frame)] = message.frameInfo;
    [self.frames removeObjectForKey:@(frame - 128)];
    kgMessage(self.key, frame, (char *)source.UTF8String, (char *)[message.body UTF8String]);
}
@end

int kgHasProfiles(void) {
    if (@available(macOS 14.0, *)) return 1;
    return 0;
}

static void failed(uintptr_t key, char *message) {
    kgStarted(key, message);
    kgStopped(key);
}

void kgOpen(uintptr_t key, uintptr_t parent, const char *url, const char *profile,
            const char *script, int width, int height) {
    @autoreleasepool {
        NSString *address = @(url), *store = @(profile), *source = @(script);
        dispatch_async(dispatch_get_main_queue(), ^{
            NSURL *target = [NSURL URLWithString:address];
            if (!webURL(target)) return failed(key, "Invalid WebKit URL");
            NSView *container = nil;
            if (parent) {
                // A window can disappear between the Gio view event and this
                // block. Compare live handles without dereferencing a stale one.
                for (NSWindow *window in NSApp.windows) {
                    if ((uintptr_t)(__bridge void *)window.contentView == parent) {
                        container = window.contentView;
                        break;
                    }
                }
                if (!container) return failed(key, "Gio window closed");
            }
            if (!hosts) hosts = [NSMutableDictionary dictionary];
            if (!parent && store.length) {
                for (KGWebHost *existing in hosts.allValues) {
                    if ([existing.profile isEqual:store]) return failed(key, "This Mini App is already open");
                }
            }
            KGWebHost *host = [KGWebHost new];
            host.key = key;
            host.profile = store;
            WKWebViewConfiguration *config = [WKWebViewConfiguration new];
            config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
            if (@available(macOS 14.0, *)) {
                if (store.length) {
                    NSUUID *identifier = [[NSUUID alloc] initWithUUIDString:store];
                    config.websiteDataStore = [WKWebsiteDataStore dataStoreForIdentifier:identifier];
                }
            }
            NSRect frame = NSMakeRect(0, 0, MAX(1, width), MAX(1, height));
            if (source.length) {
                host.frames = [NSMutableDictionary dictionary];
                WKUserScript *shim = [[WKUserScript alloc] initWithSource:source
                    injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:NO];
                [config.userContentController addUserScript:shim];
                [config.userContentController addScriptMessageHandler:host name:@"telegram"];
            } else if (!parent) {
                config.mediaTypesRequiringUserActionForPlayback = WKAudiovisualMediaTypeNone;
            }
            WKWebView *web = [[WKWebView alloc] initWithFrame:frame configuration:config];
            host.web = web;
            hosts[@(key)] = host;
            web.navigationDelegate = host;
            web.UIDelegate = host;
            for (NSString *path in @[@"URL", @"canGoBack", @"canGoForward", @"title"]) {
                [web addObserver:host forKeyPath:path options:0 context:NULL];
            }
            if (container) {
                web.hidden = YES;
                web.autoresizingMask = NSViewMinYMargin;
                [container addSubview:web];
            } else {
                NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
                    styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                        NSWindowStyleMaskResizable | NSWindowStyleMaskMiniaturizable
                    backing:NSBackingStoreBuffered defer:NO];
                host.window = window;
                window.releasedWhenClosed = NO;
                window.delegate = host;
                window.title = target.host;
                window.contentView = web;
                [window center];
                [window makeKeyAndOrderFront:nil];
                [window makeFirstResponder:web];
            }
            [web loadRequest:[NSURLRequest requestWithURL:target]];
            kgStarted(key, NULL);
        });
    }
}

void kgCommand(uintptr_t key, int op, const char *text, uint64_t request,
               uint64_t frame, int x, int y, int width, int height) {
    @autoreleasepool {
        NSString *value = @(text);
        dispatch_async(dispatch_get_main_queue(), ^{
            KGWebHost *host = hosts[@(key)];
            if (!host) return;
            WKWebView *web = host.web;
            switch (op) {
            case KGClose: [host finish]; break;
            case KGBack: [web goBack]; break;
            case KGForward: [web goForward]; break;
            case KGReload: [web reload]; break;
            case KGLoad: {
                NSURL *url = [NSURL URLWithString:value];
                if (webURL(url)) [web loadRequest:[NSURLRequest requestWithURL:url]];
                break;
            }
            case KGShow: case KGHide: [host show:op == KGShow]; break;
            case KGPlace: {
                NSView *parent = web.superview;
                NSRect rect = [parent convertRectFromBacking:NSMakeRect(x, y, MAX(0, width), MAX(0, height))];
                if (!parent.isFlipped) rect.origin.y = NSHeight(parent.bounds) - NSMaxY(rect);
                web.frame = rect;
                break;
            }
            case KGWindowBounds: {
                CGFloat top = NSMaxY(NSScreen.screens.firstObject.frame);
                [host.window setFrame:NSMakeRect(x, top-y-height, width, height) display:YES];
                kgReply(key, request, NULL, NULL, 0, 0);
                break;
            }
            case KGWindowSize: {
                NSSize size = host.window.frame.size;
                kgReply(key, request, NULL, NULL, size.width, size.height);
                break;
            }
            case KGEval: {
                if (@available(macOS 11.0, *)) {
                    WKFrameInfo *info = host.frames[@(frame)];
                    if (frame && !info) {
                        kgReply(key, request, NULL, "Frame is gone", 0, 0);
                        break;
                    }
                    [web callAsyncJavaScript:value arguments:@{} inFrame:info
                        inContentWorld:WKContentWorld.pageWorld completionHandler:^(id answer, NSError *error) {
                            if (!hosts[@(key)]) return;
                            NSString *result = [answer isKindOfClass:NSString.class] ? answer : nil;
                            kgReply(key, request, (char *)result.UTF8String,
                                    (char *)error.localizedDescription.UTF8String, 0, 0);
                        }];
                }
                break;
            }
            }
        });
    }
}
