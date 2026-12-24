package android

// NDK constants, as android/input.h, android/keycodes.h, android/configuration.h,
// android/native_activity.h, android/log.h, android/looper.h and
// android/asset_manager.h define them. Only the values the backend reads.

// Input event types (AInputEvent_getType).
const (
	InputEventTypeKey    = 1
	InputEventTypeMotion = 2
)

// Input sources (AInputEvent_getSource). A source is a class in the low
// byte plus device bits.
const (
	SourceClassPointer  = 0x00000002
	SourceTouchscreen   = 0x00001002
	SourceMouse         = 0x00002002
	SourceStylus        = 0x00004002
	SourceBluetoothPen  = 0x0000c002
	SourceTouchpad      = 0x00100008
	SourceMouseRelative = 0x00020004
	SourceJoystick      = 0x01000010
	SourceGamepad       = 0x00000401
)

// Key event actions and flags (AKeyEvent_getAction, AKeyEvent_getFlags).
const (
	KeyActionDown     = 0
	KeyActionUp       = 1
	KeyActionMultiple = 2

	KeyFlagSoftKeyboard = 0x2
	KeyFlagCanceled     = 0x20
	KeyFlagLongPress    = 0x80
)

// Meta state bits (AKeyEvent_getMetaState, AMotionEvent_getMetaState).
const (
	MetaShiftOn    = 0x01
	MetaAltOn      = 0x02
	MetaSymOn      = 0x04
	MetaFunctionOn = 0x08
	MetaCtrlOn     = 0x1000
	MetaMetaOn     = 0x10000
	MetaCapsLockOn = 0x100000
	MetaNumLockOn  = 0x200000
)

// Motion event actions (AMotionEvent_getAction). The low byte is the action,
// the next byte the index of the pointer it concerns.
const (
	MotionActionMask              = 0xff
	MotionActionPointerIndexMask  = 0xff00
	MotionActionPointerIndexShift = 8

	MotionActionDown          = 0
	MotionActionUp            = 1
	MotionActionMove          = 2
	MotionActionCancel        = 3
	MotionActionOutside       = 4
	MotionActionPointerDown   = 5
	MotionActionPointerUp     = 6
	MotionActionHoverMove     = 7
	MotionActionScroll        = 8
	MotionActionHoverEnter    = 9
	MotionActionHoverExit     = 10
	MotionActionButtonPress   = 11
	MotionActionButtonRelease = 12
)

// Motion axes (AMotionEvent_getAxisValue).
const (
	AxisX        = 0
	AxisY        = 1
	AxisPressure = 2
	AxisVScroll  = 9
	AxisHScroll  = 10
	AxisZ        = 11
	AxisRZ       = 14
	AxisHatX     = 15
	AxisHatY     = 16
	AxisLTrigger = 17
	AxisRTrigger = 18
	AxisGas      = 22
	AxisBrake    = 23
	AxisTilt     = 25
)

// Tool types (AMotionEvent_getToolType).
const (
	ToolTypeUnknown = 0
	ToolTypeFinger  = 1
	ToolTypeStylus  = 2
	ToolTypeMouse   = 3
	ToolTypeEraser  = 4
)

// Button state bits (AMotionEvent_getButtonState).
const (
	ButtonPrimary         = 1 << 0
	ButtonSecondary       = 1 << 1
	ButtonTertiary        = 1 << 2
	ButtonBack            = 1 << 3
	ButtonForward         = 1 << 4
	ButtonStylusPrimary   = 1 << 5
	ButtonStylusSecondary = 1 << 6
)

// Configuration values (AConfiguration_get*).
const (
	OrientationAny    = 0
	OrientationPort   = 1
	OrientationLand   = 2
	OrientationSquare = 3

	DensityDefault = 0
	DensityMedium  = 160
	DensityAny     = 0xfffe
	DensityNone    = 0xffff

	UIModeNightAny = 0
	UIModeNightNo  = 1
	UIModeNightYes = 2
)

// Logcat priorities (__android_log_write).
const (
	LogVerbose = 2
	LogDebug   = 3
	LogInfo    = 4
	LogWarn    = 5
	LogError   = 6
	LogFatal   = 7
)

// ANativeActivity soft-input and window flags.
const (
	ShowSoftInputImplicit  = 1
	ShowSoftInputForced    = 2
	HideSoftInputNotAlways = 2

	WindowFlagKeepScreenOn = 0x80
	WindowFlagFullscreen   = 0x400
)

// Looper results (ALooper_pollOnce) and AAsset open modes.
const (
	LooperPollWake     = -1
	LooperPollCallback = -2
	LooperPollTimeout  = -3
	LooperPollError    = -4

	LooperPrepareAllowNonCallbacks = 1

	AssetModeStreaming = 2
	AssetModeBuffer    = 3
)
