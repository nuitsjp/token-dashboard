package turzx

import (
	"bytes"
	"encoding/binary"
	"image"
)

// rgb565Regions returns the smallest rectangles covering changed pixels in
// each run of consecutive rows.
func rgb565Regions(data, previous []byte, width, height int) []image.Rectangle {
	if previous == nil {
		return []image.Rectangle{image.Rect(0, 0, width, height)}
	}

	var regions []image.Rectangle
	stride := width * 2
	for y := 0; y < height; y++ {
		row := data[y*stride : (y+1)*stride]
		old := previous[y*stride : (y+1)*stride]
		if bytes.Equal(row, old) {
			continue
		}
		// A changed row only needs its first and last differing pixels.
		left, right := 0, stride-2
		for binary.LittleEndian.Uint16(row[left:]) == binary.LittleEndian.Uint16(old[left:]) {
			left += 2
		}
		for binary.LittleEndian.Uint16(row[right:]) == binary.LittleEndian.Uint16(old[right:]) {
			right -= 2
		}
		bounds := image.Rect(left/2, y, right/2+1, y+1)
		if last := len(regions) - 1; last >= 0 && regions[last].Max.Y == y {
			regions[last] = regions[last].Union(bounds)
		} else {
			regions = append(regions, bounds)
		}
	}
	return regions
}

// Rev. A rotates the display's write direction, so RGB565 stays in upright row order.
func revAOrientation(width, height int, reverse180 bool) []byte {
	orientation := byte(100)
	if width > height {
		orientation = 102
	}
	if reverse180 {
		orientation++
	}
	command := make([]byte, 16)
	command[5], command[6] = 121, orientation
	command[7], command[8] = byte(width>>8), byte(width)
	command[9], command[10] = byte(height>>8), byte(height)
	return command
}

// Rev. A packs four 10-bit coordinates and a command into six bytes.
func revACommand(command byte, x, y, right, bottom int) []byte {
	return []byte{byte(x >> 2), byte((x&3)<<6 | y>>4), byte((y&15)<<4 | right>>6), byte((right&63)<<2 | bottom>>8), byte(bottom), command}
}
