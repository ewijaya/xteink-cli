package wallpaper

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"strings"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// Magic numbers matching XT-Cloud's image-D3rAFYG3.js encoder.
	MagicXTG uint32 = 0x00475458 // "XTG\0" (4674648)
	MagicXTH uint32 = 0x00485458 // "XTH\0" (4740184)

	ColorModeXTG uint8 = 0 // 1-bit B&W
	ColorModeXTH uint8 = 1 // 2-bit 4-level grayscale

	HeaderSize = 22
)

// Options configures e-ink wallpaper preparation.
type Options struct {
	Width      int     // Target width in pixels (default 480 for X4/X4Pro)
	Height     int     // Target height in pixels (default 800 for X4/X4Pro)
	Format     string  // "xth", "xtg", "png", "bmp", "jpg"
	Fit        string  // "cover" (default), "contain", "stretch"
	Background string  // "white" (default) or "black" for contain letterbox
	Rotate     int     // 0, 90, 180, 270 clockwise degrees
	Brightness float64 // -100..100 (default 0)
	Contrast   float64 // -100..100 (default 0)
	Gamma      float64 // >0 (default 1.0)
	Sharpen    float64 // 0..100 (default 0)
	Dither     float64 // 0..100 error diffusion strength (default 50)
	DitherAlgo string  // "floyd" (default, matches XT-Cloud) or "atkinson"
	Invert     bool
	Threshold  int    // 1-bit threshold for XTG (default 128)
	XTHLevels  [3]int // 4-level thresholds for XTH (default 43, 128, 213)
}

// Result contains the encoded output bytes and a grayscale preview image.
type Result struct {
	Width      int
	Height     int
	Format     string
	Data       []byte
	PreviewPNG []byte
}

// DefaultOptions returns sensible XTEINK X4/X4Pro defaults matching XT-Cloud's Image Maker.
func DefaultOptions() Options {
	return Options{
		Width:      480,
		Height:     800,
		Format:     "xth",
		Fit:        "cover",
		Background: "white",
		Gamma:      1.0,
		Dither:     50,
		DitherAlgo: "floyd",
		Threshold:  128,
		XTHLevels:  [3]int{43, 128, 213},
	}
}

// PresetResolution maps known XTEINK model presets to native screen dimensions.
func PresetResolution(preset string) (int, int, error) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "", "x4", "x4pro", "x4-pro", "x4classic":
		return 480, 800, nil
	case "x3":
		return 528, 792, nil
	default:
		return 0, 0, fmt.Errorf("unknown preset %q (use x4pro, x4, or x3)", preset)
	}
}

// PrepareFile loads an image from disk and prepares it for an XTEINK e-ink display.
func PrepareFile(inputPath string, opts Options) (*Result, error) {
	f, err := os.Open(inputPath)
	if err != nil {
		return nil, fmt.Errorf("open image %s: %w", inputPath, err)
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode image %s: %w", inputPath, err)
	}
	return PrepareImage(src, opts)
}

// PrepareImage resizes, tone-maps, dithers, and encodes src according to opts.
func PrepareImage(src image.Image, opts Options) (*Result, error) {
	opts = normalizeOptions(opts)
	if opts.Width <= 0 || opts.Height <= 0 || opts.Width > 4096 || opts.Height > 4096 {
		return nil, fmt.Errorf("invalid target dimensions %dx%d", opts.Width, opts.Height)
	}

	if opts.Rotate != 0 {
		src = rotateImage(src, opts.Rotate)
	}

	resized := resizeToTarget(src, opts.Width, opts.Height, opts.Fit, opts.Background)
	gray := toAdjustedGray(resized, opts)

	var quantized []uint8
	switch opts.Format {
	case "xtg":
		quantized = ditherGray(gray, opts.Width, opts.Height, opts.Dither/100.0, opts.DitherAlgo, func(v float64) uint8 {
			if v >= float64(opts.Threshold) {
				return 255
			}
			return 0
		})
	default:
		t1, t2, t3 := float64(opts.XTHLevels[0]), float64(opts.XTHLevels[1]), float64(opts.XTHLevels[2])
		quantized = ditherGray(gray, opts.Width, opts.Height, opts.Dither/100.0, opts.DitherAlgo, func(v float64) uint8 {
			switch {
			case v < t1:
				return 0
			case v < t2:
				return 85
			case v < t3:
				return 170
			default:
				return 255
			}
		})
	}

	previewImg := grayBytesToImage(quantized, opts.Width, opts.Height)
	var previewBuf bytes.Buffer
	if err := png.Encode(&previewBuf, previewImg); err != nil {
		return nil, fmt.Errorf("encode preview png: %w", err)
	}

	var outBytes []byte
	switch opts.Format {
	case "xth":
		outBytes = EncodeXTH(quantized, opts.Width, opts.Height)
	case "xtg":
		outBytes = EncodeXTG(quantized, opts.Width, opts.Height)
	case "png":
		outBytes = previewBuf.Bytes()
	case "bmp":
		var buf bytes.Buffer
		if err := bmp.Encode(&buf, previewImg); err != nil {
			return nil, fmt.Errorf("encode bmp: %w", err)
		}
		outBytes = buf.Bytes()
	case "jpg", "jpeg":
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, previewImg, &jpeg.Options{Quality: 92}); err != nil {
			return nil, fmt.Errorf("encode jpg: %w", err)
		}
		outBytes = buf.Bytes()
	default:
		return nil, fmt.Errorf("unsupported output format %q (use xth, xtg, png, bmp, or jpg)", opts.Format)
	}

	return &Result{
		Width:      opts.Width,
		Height:     opts.Height,
		Format:     opts.Format,
		Data:       outBytes,
		PreviewPNG: previewBuf.Bytes(),
	}, nil
}

// EncodeXTG encodes an 8-bit grayscale buffer into XTEINK's 1-bit .xtg binary format.
// Byte-compatible with XT-Cloud's F(gray, width, height).
func EncodeXTG(gray []uint8, width, height int) []byte {
	stride := (width + 7) / 8
	payload := make([]byte, stride*height)
	for y := 0; y < height; y++ {
		rowOffset := y * stride
		for x := 0; x < width; x++ {
			if gray[y*width+x] >= 128 {
				payload[rowOffset+(x>>3)] |= 1 << (7 - uint(x&7))
			}
		}
	}
	header := buildXTHeader(MagicXTG, uint16(width), uint16(height), ColorModeXTG, 0, payload)
	return append(header, payload...)
}

// EncodeXTH encodes an 8-bit grayscale buffer into XTEINK's 2-bit 4-level .xth binary format.
// Byte-compatible with XT-Cloud's H(gray, width, height): two column-major right-to-left bitplanes.
func EncodeXTH(gray []uint8, width, height int) []byte {
	colBytes := (height + 7) / 8
	planeHi := make([]byte, width*colBytes)
	planeLo := make([]byte, width*colBytes)

	for x := width - 1; x >= 0; x-- {
		colOffset := (width - 1 - x) * colBytes
		for y := 0; y < height; y++ {
			l := gray[y*width+x]
			var level uint8
			switch {
			case l < 43:
				level = 0
			case l < 128:
				level = 2
			case l < 213:
				level = 1
			default:
				level = 3
			}
			val := 3 - level
			shift := uint(7 - (y & 7))
			byteIdx := colOffset + (y >> 3)
			planeHi[byteIdx] |= ((val >> 1) & 1) << shift
			planeLo[byteIdx] |= (val & 1) << shift
		}
	}

	payload := make([]byte, 0, len(planeHi)+len(planeLo))
	payload = append(payload, planeHi...)
	payload = append(payload, planeLo...)
	header := buildXTHeader(MagicXTH, uint16(width), uint16(height), ColorModeXTH, 0, payload)
	return append(header, payload...)
}

// FNV1a64 matches XT-Cloud's 64-bit FNV-1a checksum used in XTG/XTH headers.
func FNV1a64(data []byte) uint64 {
	var h uint64 = 1469598103934665603
	const prime uint64 = 1099511628211
	for _, b := range data {
		h ^= uint64(b)
		h *= prime
	}
	return h
}

func buildXTHeader(magic uint32, width, height uint16, colorMode, compression uint8, payload []byte) []byte {
	hdr := make([]byte, HeaderSize)
	binary.LittleEndian.PutUint32(hdr[0:4], magic)
	binary.LittleEndian.PutUint16(hdr[4:6], width)
	binary.LittleEndian.PutUint16(hdr[6:8], height)
	hdr[8] = colorMode
	hdr[9] = compression
	binary.LittleEndian.PutUint32(hdr[10:14], uint32(len(payload)))
	binary.LittleEndian.PutUint64(hdr[14:22], FNV1a64(payload))
	return hdr
}

func normalizeOptions(o Options) Options {
	def := DefaultOptions()
	if o.Width <= 0 {
		o.Width = def.Width
	}
	if o.Height <= 0 {
		o.Height = def.Height
	}
	o.Format = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o.Format), "."))
	if o.Format == "" {
		o.Format = def.Format
	}
	if o.Format == "jpeg" {
		o.Format = "jpg"
	}
	o.Fit = strings.ToLower(strings.TrimSpace(o.Fit))
	if o.Fit == "" {
		o.Fit = def.Fit
	}
	o.Background = strings.ToLower(strings.TrimSpace(o.Background))
	if o.Background == "" {
		o.Background = def.Background
	}
	if o.Gamma <= 0 {
		o.Gamma = def.Gamma
	}
	if o.Dither < 0 {
		o.Dither = 0
	}
	if o.Dither > 100 {
		o.Dither = 100
	}
	o.DitherAlgo = strings.ToLower(strings.TrimSpace(o.DitherAlgo))
	if o.DitherAlgo == "" {
		o.DitherAlgo = def.DitherAlgo
	}
	if o.Threshold <= 0 || o.Threshold > 255 {
		o.Threshold = def.Threshold
	}
	if o.XTHLevels == ([3]int{}) {
		o.XTHLevels = def.XTHLevels
	}
	return o
}

func rotateImage(src image.Image, deg int) image.Image {
	deg = ((deg % 360) + 360) % 360
	if deg == 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	switch deg {
	case 90:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 180:
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 270:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	default:
		return src
	}
}

func resizeToTarget(src image.Image, targetW, targetH int, fit, bg string) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	bgColor := color.RGBA{255, 255, 255, 255}
	if bg == "black" {
		bgColor = color.RGBA{0, 0, 0, 255}
	}
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bgColor}, image.Point{}, draw.Src)

	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return dst
	}

	switch fit {
	case "stretch":
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, draw.Over, nil)
	case "contain":
		scale := math.Min(float64(targetW)/float64(sw), float64(targetH)/float64(sh))
		nw := max1(int(math.Round(float64(sw) * scale)))
		nh := max1(int(math.Round(float64(sh) * scale)))
		ox := (targetW - nw) / 2
		oy := (targetH - nh) / 2
		draw.CatmullRom.Scale(dst, image.Rect(ox, oy, ox+nw, oy+nh), src, sb, draw.Over, nil)
	default: // "cover" center-crop
		targetRatio := float64(targetW) / float64(targetH)
		srcRatio := float64(sw) / float64(sh)
		var cropRect image.Rectangle
		if srcRatio > targetRatio {
			cropW := max1(int(math.Round(float64(sh) * targetRatio)))
			ox := (sw - cropW) / 2
			cropRect = image.Rect(sb.Min.X+ox, sb.Min.Y, sb.Min.X+ox+cropW, sb.Max.Y)
		} else {
			cropH := max1(int(math.Round(float64(sw) / targetRatio)))
			oy := (sh - cropH) / 2
			cropRect = image.Rect(sb.Min.X, sb.Min.Y+oy, sb.Max.X, sb.Min.Y+oy+cropH)
		}
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, cropRect, draw.Over, nil)
	}
	return dst
}

func toAdjustedGray(img *image.RGBA, opts Options) []uint8 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	buf := make([]float64, w*h)

	d := opts.Contrast * 2.55
	contrastFactor := 259.0 * (d + 255.0) / (255.0 * (259.0 - d))

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := img.PixOffset(x, y)
			r := float64(img.Pix[off])
			g := float64(img.Pix[off+1])
			bl := float64(img.Pix[off+2])
			u := 0.299*r + 0.587*g + 0.114*bl
			u += opts.Brightness * 2.55
			u = contrastFactor*(u-128.0) + 128.0
			u = 255.0 * math.Pow(clampFloat(u, 0, 255)/255.0, 1.0/opts.Gamma)
			if opts.Invert {
				u = 255.0 - u
			}
			buf[y*w+x] = clampFloat(u, 0, 255)
		}
	}

	if opts.Sharpen > 0 {
		strength := opts.Sharpen / 100.0
		src := make([]float64, len(buf))
		copy(src, buf)
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				p := y*w + x
				lap := src[p]*4 - src[p-1] - src[p+1] - src[p-w] - src[p+w]
				buf[p] = clampFloat(src[p]+lap*strength, 0, 255)
			}
		}
	}

	out := make([]uint8, len(buf))
	for i, v := range buf {
		out[i] = uint8(math.Round(v))
	}
	return out
}

func ditherGray(src []uint8, w, h int, strength float64, algo string, quant func(float64) uint8) []uint8 {
	out := make([]uint8, len(src))
	work := make([]float64, len(src))
	for i, v := range src {
		work[i] = float64(v)
	}
	strength = clampFloat(strength, 0, 1)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			oldVal := clampFloat(work[idx], 0, 255)
			newVal := quant(oldVal)
			out[idx] = newVal
			if strength <= 0 {
				continue
			}
			errVal := (oldVal - float64(newVal)) * strength
			if algo == "atkinson" {
				e := errVal / 8.0
				if x+1 < w {
					work[idx+1] += e
				}
				if x+2 < w {
					work[idx+2] += e
				}
				if y+1 < h {
					row1 := idx + w
					if x > 0 {
						work[row1-1] += e
					}
					work[row1] += e
					if x+1 < w {
						work[row1+1] += e
					}
				}
				if y+2 < h {
					work[idx+2*w] += e
				}
			} else {
				// Floyd-Steinberg (exact match to XT-Cloud).
				if x+1 < w {
					work[idx+1] += errVal * (7.0 / 16.0)
				}
				if y+1 < h {
					row1 := idx + w
					if x > 0 {
						work[row1-1] += errVal * (3.0 / 16.0)
					}
					work[row1] += errVal * (5.0 / 16.0)
					if x+1 < w {
						work[row1+1] += errVal * (1.0 / 16.0)
					}
				}
			}
		}
	}
	return out
}

func grayBytesToImage(gray []uint8, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, v := range gray {
		o := i * 4
		img.Pix[o] = v
		img.Pix[o+1] = v
		img.Pix[o+2] = v
		img.Pix[o+3] = 255
	}
	return img
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}
