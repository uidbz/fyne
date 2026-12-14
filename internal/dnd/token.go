package dnd

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// sessionTypePrefix starts the private type added to native drags started by
// Fyne. The rest of the type name is a random per-process token, so a drop
// onto one of our own windows is recognised from the offered types alone,
// without requesting data from ourselves (which would deadlock on platforms
// that deliver drag data through the main loop, such as Wayland).
const sessionTypePrefix = "application/x-fyne-drag-session-"

var sessionType = newSessionType()

func newSessionType() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return sessionTypePrefix + "0"
	}
	return sessionTypePrefix + hex.EncodeToString(b)
}

// SessionType returns the private type that identifies native drags started
// by this process.
func SessionType() string {
	return sessionType
}

// IsSessionType reports whether a type is the private marker of a drag
// started by any Fyne process.
func IsSessionType(mime string) bool {
	return strings.HasPrefix(mime, sessionTypePrefix)
}

// IsOwnDrag reports whether the offered types identify a drag started by
// this process.
func IsOwnDrag(types []string) bool {
	return contains(types, sessionType)
}
