// Copyright 2025 The GoGPU Authors
// SPDX-License-Identifier: MIT

package thread

import "testing"

// BenchmarkCallVoid measures one synchronous round trip to the thread, the
// cost the app pays per frame for its render-thread hop.
func BenchmarkCallVoid(b *testing.B) {
	th := New()
	defer th.Stop()
	n := 0
	f := func() { n++ }
	b.ReportAllocs()
	for b.Loop() {
		if err := th.CallVoid(f); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCall measures a synchronous round trip that returns a value.
func BenchmarkCall(b *testing.B) {
	th := New()
	defer th.Stop()
	f := func() any { return nil }
	b.ReportAllocs()
	for b.Loop() {
		if _, err := th.Call(f); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCallVoidNested measures a synchronous call made from the thread
// itself, which runs inline.
func BenchmarkCallVoidNested(b *testing.B) {
	th := New()
	defer th.Stop()
	n := 0
	inner := func() { n++ }
	b.ReportAllocs()
	_ = th.CallVoid(func() {
		for b.Loop() {
			if err := th.CallVoid(inner); err != nil {
				b.Fatal(err)
			}
		}
	})
}
