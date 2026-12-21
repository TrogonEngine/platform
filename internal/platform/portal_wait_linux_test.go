//go:build linux && !android

package platform

import (
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

// portalReply encodes a METHOD_RETURN or METHOD_ERROR for replyTo.
func portalReply(msgType byte, replyTo uint32, errName string) []byte {
	hdr := newMsgBuf(16)
	dbusWriteHdrField(hdr, dbusFieldReplySerial, "u", func() { hdr.u32(replyTo) })
	if errName != "" {
		dbusWriteHdrField(hdr, dbusFieldErrorName, "s", func() { hdr.str(errName) })
	}
	var fixed [16]byte
	fixed[0] = 'l'
	fixed[1] = msgType
	fixed[3] = 1
	binary.LittleEndian.PutUint32(fixed[8:], 99)
	binary.LittleEndian.PutUint32(fixed[12:], uint32(len(hdr.data)))
	msg := append(fixed[:], hdr.data...)
	return append(msg, make([]byte, (8-len(msg)%8)%8)...)
}

func portalURIResponse(uri string) []byte {
	b := newMsgBuf(0)
	b.u32(0)
	lp, cp := b.arrayStart(8)
	b.padTo(8)
	b.str("uris")
	b.sig("as")
	ilp, icp := b.arrayStart(4)
	b.str(uri)
	b.arrayEnd(ilp, icp)
	b.arrayEnd(lp, cp)
	return b.data
}

// A portal that refuses the call never showed a dialog, so the caller may
// fall back to zenity or kdialog.
func TestWaitResponse_MethodErrorIsPortalUnavailable(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	go func() {
		defer server.Close()
		server.Write(portalReply(dbusMsgError, 3, "org.freedesktop.DBus.Error.ServiceUnknown"))
	}()

	_, err := (&dbusConn{rw: client}).waitResponse(3, "/req")
	if !errors.Is(err, errPortalUnavailable) {
		t.Fatalf("err = %v, want errPortalUnavailable", err)
	}
}

// Once the dialog is up, the user may take longer than the call timeout.
func TestWaitResponse_UserMayTakeLongerThanCallTimeout(t *testing.T) {
	old := portalCallTimeout
	portalCallTimeout = 50 * time.Millisecond
	defer func() { portalCallTimeout = old }()

	client, server := net.Pipe()
	defer client.Close()
	const handle = "/org/freedesktop/portal/desktop/request/1_1/t"
	go func() {
		defer server.Close()
		server.Write(portalReply(dbusMsgReturn, 7, ""))
		time.Sleep(200 * time.Millisecond)
		server.Write(dbusEncodeMsg(dbusMsgSignal, 2, "", handle,
			"org.freedesktop.portal.Request", "Response", "ua{sv}", portalURIResponse("file:///tmp/slow.txt")))
	}()

	paths, err := (&dbusConn{rw: client}).waitResponse(7, handle)
	if err != nil {
		t.Fatalf("waitResponse: %v", err)
	}
	if !slices.Equal(paths, []string{"/tmp/slow.txt"}) {
		t.Fatalf("paths = %v", paths)
	}
}

// A portal that never answers the call is given up on.
func TestWaitResponse_CallTimeout(t *testing.T) {
	old := portalCallTimeout
	portalCallTimeout = 50 * time.Millisecond
	defer func() { portalCallTimeout = old }()

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if _, err := (&dbusConn{rw: client}).waitResponse(7, "/req"); err == nil {
		t.Fatal("waitResponse returned without a reply")
	}
}
