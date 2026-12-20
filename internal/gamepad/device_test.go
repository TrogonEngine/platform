package gamepad

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fixture reads devices in the format of /proc/bus/input/devices.
func fixture(t *testing.T, name string) []Device {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "devices", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "# Authored, not captured") && !strings.HasPrefix(string(data), "# Captured") {
		t.Fatalf("%s does not say whether it was captured or authored", name)
	}
	var out []Device
	for block := range strings.SplitSeq(string(data), "\n\n") {
		if !strings.HasPrefix(block, "I:") {
			continue
		}
		var d Device
		for line := range strings.SplitSeq(block, "\n") {
			kind, rest, _ := strings.Cut(line, ": ")
			key, v, _ := strings.Cut(rest, "=")
			hex := func(out []uint64) {
				if err := parseBits(v, 64, out); err != nil {
					t.Fatal(err)
				}
			}
			switch kind + key {
			case "IBus":
				for f := range strings.FieldsSeq(rest) {
					k, v, _ := strings.Cut(f, "=")
					n, err := strconv.ParseUint(v, 16, 16)
					if err != nil {
						t.Fatal(err)
					}
					*map[string]*uint16{"Bus": &d.Bus, "Vendor": &d.Vendor, "Product": &d.Product, "Version": &d.Version}[k] = uint16(n)
				}
			case "NName":
				d.Name = strings.Trim(v, `"`)
			case "PPhys":
				d.Phys = v
			case "SSysfs":
				d.ID = v
			case "HHandlers":
				d.Node = strings.Fields(v)[0]
			case "BPROP":
				var b [1]uint64
				hex(b[:])
				d.Props = b[0]
			case "BKEY":
				hex(d.Keys[:])
			case "BFF":
				hex(d.FF[:])
			case "BREL":
				var b [1]uint64
				hex(b[:])
				d.Rel = b[0]
			case "BABS":
				var b [1]uint64
				hex(b[:])
				d.Abs = b[0]
			}
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		t.Fatalf("no device in %s", name)
	}
	return out
}

// TestEvdevClassification: every node of every fixture gets exactly its
// class, and only the right ones are read. Names are blanked first: they
// must not matter.
func TestEvdevClassification(t *testing.T) {
	cases := []struct {
		fixture string
		classes []Class
		read    []string
	}{
		{"xbox", []Class{Gamepad}, []string{"event5"}},
		{"dualsense", []Class{Gamepad, Motion, Touchpad}, []string{"event6"}},
		{"switch-pro", []Class{Gamepad, Motion}, []string{"event9"}},
		{"keyboard-with-axes", []Class{Keyboard, Other, Keyboard}, nil},
		{"mouse", []Class{Mouse}, nil},
		{"steam-virtual", []Class{Gamepad, Gamepad, Mouse, Gamepad}, []string{"event20"}},
		{"two-pad-nodes", []Class{Gamepad, Gamepad}, []string{"event15"}},
		{"flight-stick", []Class{Joystick}, nil},
	}
	files, err := filepath.Glob("testdata/devices/*.txt")
	if err != nil || len(files) != len(cases) {
		t.Fatalf("%d fixtures, %d cases, %v", len(files), len(cases), err)
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			devs := fixture(t, tc.fixture)
			var classes []Class
			for i := range devs {
				devs[i].Name = ""
				classes = append(classes, Classify(&devs[i]))
			}
			if !slices.Equal(classes, tc.classes) {
				t.Errorf("classes %v, want %v", classes, tc.classes)
			}
			var read []string
			for _, d := range Select(devs, func(*Device) bool { return false }) {
				read = append(read, d.Node)
			}
			if !slices.Equal(read, tc.read) {
				t.Errorf("reads %v, want %v", read, tc.read)
			}
		})
	}
	if got := Select(fixture(t, "flight-stick"), func(*Device) bool { return true }); len(got) != 1 {
		t.Error("a mapped joystick was not selected")
	}
}

func TestParseBits(t *testing.T) {
	for _, tc := range []struct {
		in       string
		wordBits int
		want     [2]uint64
		ok       bool
	}{
		{"0", 64, [2]uint64{}, true},
		{"", 64, [2]uint64{}, true},
		{"2 1", 64, [2]uint64{1, 2}, true},
		{"2 1", 32, [2]uint64{1 | 2<<32, 0}, true},
		{"0 0 3", 64, [2]uint64{3}, true},
		{"1 0 0", 64, [2]uint64{}, false},
		{"zz", 64, [2]uint64{}, false},
		{"100000000", 32, [2]uint64{}, false},
		{strings.Repeat("0 ", 600), 64, [2]uint64{}, false},
	} {
		var got [2]uint64
		err := parseBits(tc.in, tc.wordBits, got[:])
		if (err == nil) != tc.ok || err == nil && got != tc.want {
			t.Errorf("%q: %x %v", tc.in, got, err)
		}
	}
}
