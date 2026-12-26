package turzx

import (
	"bytes"
	"crypto/cipher"
	"crypto/des"
	"encoding/binary"
	"errors"
	"image"
	"reflect"
	"testing"
	"time"
)

func BenchmarkRGB565Regions(b *testing.B) {
	const width, height = 480, 320
	previous := make([]byte, width*height*2)
	for _, tc := range []struct {
		name string
		area image.Rectangle
	}{
		{"unchanged", image.Rectangle{}},
		{"small", image.Rect(208, 150, 272, 170)},
		{"full", image.Rect(0, 0, width, height)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data := bytes.Clone(previous)
			for y := tc.area.Min.Y; y < tc.area.Max.Y; y++ {
				for x := tc.area.Min.X; x < tc.area.Max.X; x++ {
					data[(y*width+x)*2+1] = 1
				}
			}
			for b.Loop() {
				rgb565Regions(data, previous, width, height)
			}
		})
	}
}

func TestRGB565Regions(t *testing.T) {
	const width, height = 4, 5
	data := make([]byte, width*height*2)

	t.Run("nil previous covers full screen", func(t *testing.T) {
		got := rgb565Regions(data, nil, width, height)
		want := []image.Rectangle{image.Rect(0, 0, width, height)}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("regions = %v, want %v", got, want)
		}
	})

	t.Run("same image is empty", func(t *testing.T) {
		previous := append([]byte(nil), data...)
		if got := rgb565Regions(data, previous, width, height); len(got) != 0 {
			t.Fatalf("regions = %v, want no regions", got)
		}
	})

	t.Run("changed row runs use union bounds and detect second byte", func(t *testing.T) {
		previous := make([]byte, len(data))
		changed := append([]byte(nil), previous...)
		setByte := func(x, y, byteOffset int, value byte) {
			changed[(y*width+x)*2+byteOffset] = value
		}
		setByte(1, 0, 0, 1)
		setByte(0, 1, 1, 1)
		setByte(3, 1, 0, 2)
		setByte(2, 3, 0, 3)
		setByte(1, 4, 1, 2)

		got := rgb565Regions(changed, previous, width, height)
		want := []image.Rectangle{
			image.Rect(0, 0, 4, 2),
			image.Rect(1, 3, 3, 5),
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("regions = %v, want %v", got, want)
		}
	})
}

func TestRevAFullScreenBitmapCoordinates(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		packet        []byte
	}{
		{480, 320, []byte{0, 0, 7, 125, 63, 197}},
		{320, 480, []byte{0, 0, 4, 253, 223, 197}},
	} {
		if got := revACommand(197, 0, 0, tc.width-1, tc.height-1); !bytes.Equal(got, tc.packet) {
			t.Fatalf("%dx%d bitmap header: % X", tc.width, tc.height, got)
		}
	}
}

func TestRevAOrientation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		reverse180    bool
		packet        []byte
	}{
		{"portrait", 320, 480, false, []byte{0, 0, 0, 0, 0, 121, 100, 1, 64, 1, 224, 0, 0, 0, 0, 0}},
		{"reverse portrait", 320, 480, true, []byte{0, 0, 0, 0, 0, 121, 101, 1, 64, 1, 224, 0, 0, 0, 0, 0}},
		{"landscape", 480, 320, false, []byte{0, 0, 0, 0, 0, 121, 102, 1, 224, 1, 64, 0, 0, 0, 0, 0}},
		{"reverse landscape", 480, 320, true, []byte{0, 0, 0, 0, 0, 121, 103, 1, 224, 1, 64, 0, 0, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := revAOrientation(tc.width, tc.height, tc.reverse180); !bytes.Equal(got, tc.packet) {
				t.Fatalf("orientation header: % X, want % X", got, tc.packet)
			}
		})
	}
}

func TestPacket(t *testing.T) {
	now := time.Date(2026, 9, 27, 1, 2, 3, 4_000_000, time.Local)
	p, timestamp := packet(cmdJPEG, []byte{1, 2, 3}, now)
	if len(p) != 515 || p[510] != 0xA1 || p[511] != 0x1A || p[512] != 1 {
		t.Fatalf("control part trailer or payload is wrong: % X", p[504:])
	}
	if want := uint32((3723*time.Second + 4*time.Millisecond).Milliseconds()); timestamp != want {
		t.Fatalf("timestamp %d, want %d", timestamp, want)
	}
	block, _ := des.NewCipher(desKey)
	header := make([]byte, 504)
	cipher.NewCBCDecrypter(block, desKey).CryptBlocks(header, p[:504])
	if header[0] != cmdJPEG || header[2] != 0x1A || header[3] != 0x6D ||
		binary.LittleEndian.Uint32(header[4:]) != timestamp || binary.BigEndian.Uint32(header[8:]) != 3 {
		t.Fatalf("header % X", header[:12])
	}
}

func TestCheckResponse(t *testing.T) {
	ok := []byte{cmdJPEG, 0xC8, 0x78, 0x56, 0x34, 0x12}
	if err := checkResponse(cmdJPEG, 0x12345678, ok); err != nil {
		t.Fatal(err)
	}
	if checkResponse(cmdJPEG, 0x12345679, ok) == nil || checkResponse(cmdSync, 0x12345678, ok) == nil || checkResponse(cmdJPEG, 0x12345678, ok[:5]) == nil {
		t.Fatal("a mismatching response was accepted")
	}
}

func TestSyncEchoDuringStartup(t *testing.T) {
	// Prefixes captured on three USB reconnects of a 9.2-inch panel.
	for _, response := range [][]byte{
		{0x5E, 0x5A, 0xDB, 0xB8, 0x65, 0x6C, 0x5E, 0x42, 0xCF, 0xF0, 0xDE, 0x25, 0x70, 0x9C, 0x62, 0xF9},
		{0x5E, 0x5C, 0x23, 0xE2, 0x77, 0x4E, 0x39, 0x9D, 0x82, 0x66, 0x5E, 0x40, 0x9B, 0xBA},
		{0x5E, 0x43, 0xF5, 0x5E, 0x5B, 0xBE, 0x53, 0x8D, 0xB9, 0xE7, 0x55, 0x4F, 0x21, 0x2F, 0xED, 0x08},
	} {
		if err := checkResponse(cmdSync, 1, response); !errors.Is(err, ErrSyncEcho) {
			t.Fatalf("sync echo % X: %v", response, err)
		}
		if err := checkResponse(cmdJPEG, 1, response); err == nil || errors.Is(err, ErrSyncEcho) {
			t.Fatalf("JPEG response classified as startup echo or success: %v", err)
		}
	}
	for _, response := range [][]byte{nil, {'^'}, {'^', 'x'}, {cmdSync, 0xC8, 2, 0, 0, 0}} {
		if err := checkResponse(cmdSync, 1, response); err == nil || errors.Is(err, ErrSyncEcho) {
			t.Fatalf("unexpected sync response % X: %v", response, err)
		}
	}
	if err := checkResponse(cmdSync, 1, []byte{cmdSync, 0xC8, 1, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
}
