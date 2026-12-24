//go:build linux && !android

package platform

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"
)

// Where the desktop portal has the text size of the desktop. GNOME and the
// desktops that take its settings store a factor there. KDE answers 1: its
// scale is that of the display, on X11 (Xft.dpi) as on Wayland, and what it has
// for texts is the size of each font.
const (
	portalDest            = "org.freedesktop.portal.Desktop"
	portalPath            = "/org/freedesktop/portal/desktop"
	portalSettings        = "org.freedesktop.portal.Settings"
	portalTextSizeGroup   = "org.gnome.desktop.interface"
	portalTextSizeKey     = "text-scaling-factor"
	dbusDest              = "org.freedesktop.DBus"
	dbusPath              = "/org/freedesktop/DBus"
	minTextScale          = .5
	maxTextScale          = 3
	portalTextSizeMatches = "type='signal',sender='" + portalDest + "',path='" + portalPath +
		"',interface='" + portalSettings + "',member='SettingChanged',arg0='" + portalTextSizeGroup + "'"
)

// textScale is the text size of the desktop. It asks the portal in the
// background and hears of every change, so that nobody waits for the portal:
// until it has answered, the factor is 1. A nil textScale is always 1.
type textScale struct {
	bits    atomic.Uint64 // of the factor as a float64, 0 while it is not known
	first   atomic.Uint64 // the same of the first one
	changed atomic.Bool
	stop    context.CancelFunc
	done    chan struct{}
}

// watchTextScale starts to follow the text size. It calls wake from another
// goroutine when the size is another one, and never after close.
func watchTextScale(wake func()) *textScale {
	ctx, cancel := context.WithCancel(context.Background())
	t := &textScale{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(t.done)
		if err := t.run(ctx, wake); err != nil && ctx.Err() == nil {
			logger().Debug("text size of the desktop is not available", "err", err)
		}
	}()
	return t
}

// factor returns the text size, where 1 is the normal one.
func (t *textScale) factor() float64 {
	if t == nil {
		return 1
	}
	return orOne(t.bits.Load())
}

// atStart returns the text size that the desktop had at first.
func (t *textScale) atStart() float64 {
	if t == nil {
		return 1
	}
	return orOne(t.first.Load())
}

func orOne(bits uint64) float64 {
	if bits == 0 {
		return 1
	}
	return math.Float64frombits(bits)
}

// set keeps a factor and reports whether it is another one than before.
func (t *textScale) set(factor float64) bool {
	before := t.factor()
	bits := math.Float64bits(min(max(factor, minTextScale), maxTextScale))
	t.first.CompareAndSwap(0, bits)
	t.bits.Store(bits)
	if t.factor() == before {
		return false
	}
	t.changed.Store(true)
	return true
}

// takeChange reports whether the size has changed since the last call.
func (t *textScale) takeChange() bool {
	return t != nil && t.changed.Swap(false)
}

// close ends the watching and waits for it.
func (t *textScale) close() {
	if t == nil {
		return
	}
	t.stop()
	<-t.done
}

// run listens until ctx ends or the bus goes away.
func (t *textScale) run(ctx context.Context, wake func()) error {
	conn, err := dbusConnectContext(ctx)
	if err != nil {
		return err
	}
	defer conn.rw.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.rw.Close() })()

	// Listen before asking, so that no change falls in between.
	body := newMsgBuf(0)
	body.str(portalTextSizeMatches)
	if _, err := conn.sendCall(dbusDest, dbusPath, dbusDest, "AddMatch", "s", body.data); err != nil {
		return err
	}
	body = newMsgBuf(0)
	body.str(portalTextSizeGroup)
	body.str(portalTextSizeKey)
	asked, err := conn.sendCall(portalDest, portalPath, portalSettings, "Read", "ss", body.data)
	if err != nil {
		return err
	}
	for {
		msg, err := conn.readMsg()
		if err != nil {
			return err
		}
		var factor float64
		switch {
		case msg.Type == dbusMsgError && msg.ReplyTo == asked:
			// The portal may start later, and then tells of changes.
			logger().Debug("text size of the desktop is not known", "err", msg.ErrorName)
			continue
		case msg.Type == dbusMsgReturn && msg.ReplyTo == asked:
			factor, err = newMsgDecoder(msg.Body, 0).readVariantF64()
		case msg.Type == dbusMsgSignal && msg.Interface == portalSettings && msg.Member == "SettingChanged":
			var ok bool
			if factor, ok, err = decodeTextScaleChange(msg.Body); err == nil && !ok {
				continue
			}
		default:
			continue
		}
		if err != nil || math.IsNaN(factor) || factor <= 0 {
			logger().Debug("text size of the desktop is not a number", "factor", factor, "err", err)
			continue
		}
		if t.set(factor) {
			wake()
		}
	}
}

// decodeTextScaleChange returns the factor in a SettingChanged signal, and
// false if the signal is about another setting.
func decodeTextScaleChange(body []byte) (factor float64, ok bool, err error) {
	d := newMsgDecoder(body, 0)
	group, err := d.readStr()
	if err != nil {
		return 0, false, err
	}
	key, err := d.readStr()
	if err != nil || group != portalTextSizeGroup || key != portalTextSizeKey {
		return 0, false, err
	}
	factor, err = d.readVariantF64()
	return factor, err == nil, err
}

// readVariantF64 reads a variant with a floating point number. The portal's
// Read puts the variant of the setting in another one.
func (d *msgDecoder) readVariantF64() (float64, error) {
	for range 4 {
		sig, err := d.readSig()
		if err != nil {
			return 0, err
		}
		switch sig {
		case "v":
		case "d":
			if err := d.alignTo(8); err != nil {
				return 0, err
			}
			if d.pos+8 > len(d.data) {
				return 0, io.ErrUnexpectedEOF
			}
			v := math.Float64frombits(binary.LittleEndian.Uint64(d.data[d.pos:]))
			d.pos += 8
			return v, nil
		default:
			return 0, fmt.Errorf("dbus: a number is expected, not %q", sig)
		}
	}
	return 0, errors.New("dbus: too many variants in each other")
}

// fontScaleX11 returns the text size that is missing in the scale of an X11
// display. A desktop with GNOME's settings daemon writes Xft.dpi as the text
// size times a whole scale of its windows. The scale of the display comes from
// there once, at the start, and has the text size of that moment in it: only
// what has changed since then is left to apply.
func fontScaleX11(now, atStart, xftScale float64) float64 {
	if windows := xftScale / atStart; windows >= .99 && math.Abs(windows-math.Round(windows)) < .01 {
		return now / atStart
	}
	return now
}
