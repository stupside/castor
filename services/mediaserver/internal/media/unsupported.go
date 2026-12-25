package media

import "errors"

// ErrUnsupported is a control the device does not have.
var ErrUnsupported = errors.New("the device does not have this control")
