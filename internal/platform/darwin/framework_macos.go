//go:build darwin && !ios

package darwin

// uiFrameworkPath is the UI framework the runtime loads with Foundation.
const uiFrameworkPath = "/System/Library/Frameworks/AppKit.framework/AppKit"
