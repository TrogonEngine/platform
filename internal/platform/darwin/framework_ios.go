package darwin

// uiFrameworkPath is the UI framework the runtime loads with Foundation. On
// iOS this package serves the UIKit backend (internal/platform's *_ios.go
// files) its Objective-C runtime helpers; the AppKit parts of the package
// are built but never called there.
const uiFrameworkPath = "/System/Library/Frameworks/UIKit.framework/UIKit"
