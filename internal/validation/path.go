package validation

import (
	"regexp"
)

var Path = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`)
var PathSegment = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var SubID = regexp.MustCompile(`^[a-z0-9]{16}$`)
