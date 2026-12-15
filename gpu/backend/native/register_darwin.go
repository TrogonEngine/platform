//go:build darwin

package native

import (
	"github.com/gogpu/gputypes"
	"github.com/trogonengine/platform/gpu/types"
)

// BackendInfo returns the backend display name and mask for the given graphics API.
func BackendInfo(api types.GraphicsAPI) (name string, mask gputypes.Backends) {
	switch api {
	case types.GraphicsAPISoftware:
		return "Pure Go (Software)", gputypes.BackendsSoftware
	default: // Metal (default on macOS)
		return "Pure Go (Metal)", gputypes.BackendsMetal
	}
}
