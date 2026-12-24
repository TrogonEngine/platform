//go:build linux

package x11

import "time"

const (
	// repeatPairWait is how long the reader waits for the press that follows
	// the release of an auto-repeat. The server sends both at once, but they
	// may arrive in two reads. A real release is that much later.
	repeatPairWait = 5 * time.Millisecond
	// repeatPairTime is how many milliseconds of server time may lie between
	// the two. Most servers give them the same time; nobody lets go of a key
	// and presses it again this fast.
	repeatPairTime = 20
)

// repeats reports whether the release is one of a key that is still held: a
// server without detectable auto-repeat sends a release right before each
// repeated press. Only the reader loop calls it, as it looks at what comes
// next on the connection.
func (c *Connection) repeats(release *KeyReleaseEvent) bool {
	if c.detectableRepeat.Load() {
		return false
	}
	if c.reader.Buffered() < 32 {
		if err := c.conn.SetReadDeadline(time.Now().Add(repeatPairWait)); err != nil {
			return false
		}
		defer func() { _ = c.conn.SetReadDeadline(time.Time{}) }()
	}
	next, err := c.reader.Peek(32)
	if err != nil || next[0]&0x7F != EventKeyPress {
		return false // an error of the connection comes up again in the next read
	}
	event, err := c.parseEvent(next)
	press, ok := event.(*KeyPressEvent)
	return err == nil && ok && press.Detail == release.Detail && press.Event == release.Event &&
		press.Time-release.Time <= repeatPairTime
}
