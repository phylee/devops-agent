#import <Cocoa/Cocoa.h>

// Wails 默认只给窗口缩放能力，绿色按钮不会进入系统全屏。这里声明窗口支持
// 原生全屏，并把绿色按钮的点击接到 toggleFullScreen:，同时保留 Option 点击缩放。
@interface DevOpsFullscreenButton : NSObject
- (void)toggleFullscreen:(id)sender;
@end

@implementation DevOpsFullscreenButton
- (void)toggleFullscreen:(id)sender {
    // 全屏时绿色按钮可能属于标题栏覆盖窗口，必须操作主窗口才能退出全屏。
    NSWindow *window = [NSApp mainWindow];
    if (window == nil) {
        for (NSWindow *candidate in [NSApp windows]) {
            if ([candidate isVisible]) {
                window = candidate;
                break;
            }
        }
    }
    if (window == nil) {
        window = [sender window];
    }
    if (window == nil) {
        return;
    }
    if (([NSEvent modifierFlags] & NSEventModifierFlagOption) != 0) {
        [window zoom:nil];
        return;
    }
    [window toggleFullScreen:nil];
}
@end

static DevOpsFullscreenButton *fullscreenButtonTarget;

static void applyNativeFullscreen(void) {
    NSWindow *window = [NSApp mainWindow];
    if (window == nil) {
        for (NSWindow *candidate in [NSApp windows]) {
            if ([candidate isVisible]) {
                window = candidate;
                break;
            }
        }
    }
    if (window == nil) {
        return;
    }
    NSWindowCollectionBehavior behavior = [window collectionBehavior];
    behavior |= NSWindowCollectionBehaviorFullScreenPrimary;
    [window setCollectionBehavior:behavior];

    NSButton *zoom = [window standardWindowButton:NSWindowZoomButton];
    if (zoom != nil) {
        if (fullscreenButtonTarget == nil) {
            fullscreenButtonTarget = [DevOpsFullscreenButton new];
        }
        [zoom setEnabled:YES];
        [zoom setTarget:fullscreenButtonTarget];
        [zoom setAction:@selector(toggleFullscreen:)];
    }
}

void enableNativeFullscreen(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        applyNativeFullscreen();
        NSNotificationCenter *center = [NSNotificationCenter defaultCenter];
        for (NSString *name in @[NSWindowDidBecomeMainNotification, NSWindowDidEnterFullScreenNotification, NSWindowDidExitFullScreenNotification]) {
            [center addObserverForName:name object:nil queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *note) {
                applyNativeFullscreen();
            }];
        }
    });
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.4 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        applyNativeFullscreen();
    });
}
