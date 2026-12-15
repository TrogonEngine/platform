//go:build linux

package wayland

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// OutputInfo is what the compositor says about one output.
type OutputInfo struct {
	// Global and Version bind the output on another connection: registry names
	// are the same for every client.
	Global, Version uint32
	// Name is the compositor's name for it, such as "DP-1".
	Name string
	// Make and Model come from the display itself.
	Make, Model string
	// X and Y are the position in the compositor's space.
	X, Y int32
	// Width and Height are the current mode's size in pixels.
	Width, Height int32
	// Refresh is the current mode's rate in millihertz, 0 if unknown.
	Refresh int32
}

// maxOutputVersion is the newest wl_output version this package understands.
const maxOutputVersion = 4

// ListOutputs asks the compositor for its outputs over a connection of its
// own, so it sees displays plugged in after the window opened and never
// competes with the window's event dispatch.
func ListOutputs() ([]OutputInfo, error) {
	display, err := Connect()
	if err != nil {
		return nil, err
	}
	defer func() { _ = display.Close() }()
	registry, err := display.GetRegistry()
	if err != nil {
		return nil, err
	}
	if err := display.Roundtrip(); err != nil {
		return nil, fmt.Errorf("wayland: list globals: %w", err)
	}

	names := registry.FindAllGlobals(InterfaceWlOutput)
	slices.Sort(names) // announcement order, not map order
	outputs := make([]*WlOutput, 0, len(names))
	for _, name := range names {
		global := registry.GetGlobal(name)
		if global == nil {
			continue
		}
		version := min(global.Version, maxOutputVersion)
		id, err := registry.BindOutput(name, version)
		if err != nil {
			return nil, err
		}
		output := NewWlOutput(display, id)
		output.info.Global, output.info.Version = name, version
		outputs = append(outputs, output)
	}
	if err := display.Roundtrip(); err != nil {
		return nil, fmt.Errorf("wayland: read outputs: %w", err)
	}

	infos := make([]OutputInfo, 0, len(outputs))
	for _, output := range outputs {
		infos = append(infos, output.Info())
	}
	nameOutputs(infos)
	return infos, nil
}

// Info returns what the compositor has said about the output so far.
func (o *WlOutput) Info() OutputInfo {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.info
}

// nameOutputs names the outputs of compositors older than wl_output 4, which
// send no name: the make and model, numbered when two displays share them.
func nameOutputs(infos []OutputInfo) {
	seen := map[string]int{}
	for i := range infos {
		info := &infos[i]
		if info.Name == "" {
			info.Name = cmp.Or(strings.TrimSpace(info.Make+" "+info.Model), "Display")
		}
		seen[info.Name]++
		if n := seen[info.Name]; n > 1 {
			info.Name = fmt.Sprintf("%s (%d)", info.Name, n)
		}
	}
}
