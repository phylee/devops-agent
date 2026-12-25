package identity

import (
	"regexp"
)

var SHADigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var LabelValue = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,120}$`)
