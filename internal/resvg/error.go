package resvg

import "errors"

// ErrInvalidSVG indicates that the renderer rejected the supplied document.
var ErrInvalidSVG = errors.New("invalid SVG")
