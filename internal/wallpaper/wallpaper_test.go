package wallpaper

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

func makeGradientImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x * 255) / max1(w-1))
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return img
}

func TestEncodeXTHMatchesXTCloudSpec(t *testing.T) {
	// 4x8 grayscale test block exercising all 4 quantization levels: 0, 85, 170, 255.
	w, h := 4, 8
	gray := make([]uint8, w*h)
	levels := []uint8{0, 85, 170, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			gray[y*w+x] = levels[x]
		}
	}

	out := EncodeXTH(gray, w, h)
	colBytes := (h + 7) / 8
	expectedPayload := 2 * w * colBytes
	if len(out) != HeaderSize+expectedPayload {
		t.Fatalf("unexpected XTH length: got %d, want %d", len(out), HeaderSize+expectedPayload)
	}
	if magic := binary.LittleEndian.Uint32(out[0:4]); magic != MagicXTH {
		t.Fatalf("bad XTH magic: 0x%x", magic)
	}
	if gotW := binary.LittleEndian.Uint16(out[4:6]); int(gotW) != w {
		t.Fatalf("bad width: %d", gotW)
	}
	if gotH := binary.LittleEndian.Uint16(out[6:8]); int(gotH) != h {
		t.Fatalf("bad height: %d", gotH)
	}
	if out[8] != ColorModeXTH || out[9] != 0 {
		t.Fatalf("bad mode/compression: %d/%d", out[8], out[9])
	}
	if gotLen := binary.LittleEndian.Uint32(out[10:14]); int(gotLen) != expectedPayload {
		t.Fatalf("bad payload length: %d", gotLen)
	}
	payload := out[HeaderSize:]
	if gotHash := binary.LittleEndian.Uint64(out[14:22]); gotHash != FNV1a64(payload) {
		t.Fatalf("checksum mismatch: header=%x computed=%x", gotHash, FNV1a64(payload))
	}
}

func TestEncodeXTGMatchesXTCloudSpec(t *testing.T) {
	w, h := 16, 4
	gray := make([]uint8, w*h)
	for i := range gray {
		if i%2 == 0 {
			gray[i] = 255
		}
	}
	out := EncodeXTG(gray, w, h)
	expectedPayload := ((w + 7) / 8) * h
	if len(out) != HeaderSize+expectedPayload {
		t.Fatalf("unexpected XTG length: got %d, want %d", len(out), HeaderSize+expectedPayload)
	}
	if magic := binary.LittleEndian.Uint32(out[0:4]); magic != MagicXTG {
		t.Fatalf("bad XTG magic: 0x%x", magic)
	}
	// Alternating white/black pixels in MSB-first packing => 0b10101010 = 0xAA.
	if out[HeaderSize] != 0xAA {
		t.Fatalf("expected 0xAA first byte, got 0x%02X", out[HeaderSize])
	}
	if gotHash := binary.LittleEndian.Uint64(out[14:22]); gotHash != FNV1a64(out[HeaderSize:]) {
		t.Fatalf("XTG checksum mismatch")
	}
}

func TestPrepareImageFormatsAndAlgorithms(t *testing.T) {
	src := makeGradientImage(1000, 600)
	for _, tc := range []struct {
		format string
		fit    string
		algo   string
	}{
		{"xth", "cover", "floyd"},
		{"xth", "contain", "atkinson"},
		{"xtg", "stretch", "floyd"},
		{"png", "cover", "atkinson"},
		{"bmp", "contain", "floyd"},
		{"jpg", "cover", "floyd"},
	} {
		opts := DefaultOptions()
		opts.Width = 120
		opts.Height = 200
		opts.Format = tc.format
		opts.Fit = tc.fit
		opts.DitherAlgo = tc.algo
		res, err := PrepareImage(src, opts)
		if err != nil {
			t.Fatalf("PrepareImage(%+v) failed: %v", tc, err)
		}
		if res.Width != 120 || res.Height != 200 || len(res.Data) == 0 || len(res.PreviewPNG) == 0 {
			t.Fatalf("unexpected result for %+v: %dx%d data=%d preview=%d", tc, res.Width, res.Height, len(res.Data), len(res.PreviewPNG))
		}
	}
}
