//go:build android && !arm64

package platform

import "errors"

// newActivityCallback fails: Trogon Native has C callbacks on Android arm64 only,
// the one Android architecture the backend supports.
func newActivityCallback(any) (uintptr, error) {
	return 0, errors.New("android: only arm64 is supported")
}
