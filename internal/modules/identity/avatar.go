package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig
	_ "image/png"  // DecodeConfig
	"strings"
)

// maxAvatarPixels refuses small files that unpack into a huge picture and freeze the browsers showing it.
const maxAvatarPixels = 100_000_000

// avatar is a checked profile photo, ready to store.
type avatar struct {
	data        []byte
	contentType string
	ext         string
}

// parseAvatar reads the FE's data URL. It accepts JPG and PNG by content (not by the declared type) and
// removes the metadata: phone photos carry the place they were taken, and avatars are public.
// problem is the Thai field error, or "".
func parseAvatar(dataURL string, maxBytes int64) (a avatar, problem string) {
	const badFile = "ใช้ไฟล์ JPG หรือ PNG เท่านั้น"
	head, body, ok := strings.Cut(dataURL, ",")
	if !ok || !strings.HasPrefix(head, "data:image/") || !strings.HasSuffix(head, ";base64") {
		return avatar{}, badFile
	}
	tooLarge := fmt.Sprintf("ไฟล์ใหญ่เกิน %.3g MB", float64(maxBytes)/(1<<20))
	if int64(len(body)) > maxBytes/3*4+4 {
		return avatar{}, tooLarge
	}
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return avatar{}, badFile
	}
	if int64(len(raw)) > maxBytes {
		return avatar{}, tooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return avatar{}, badFile
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxAvatarPixels {
		return avatar{}, "รูปมีขนาดใหญ่เกินไป"
	}
	switch format {
	case "jpeg":
		a = avatar{data: stripJPEG(raw), contentType: "image/jpeg", ext: ".jpg"}
	case "png":
		a = avatar{data: stripPNG(raw), contentType: "image/png", ext: ".png"}
	}
	if a.data == nil {
		return avatar{}, badFile
	}
	return a, ""
}

// JPEG markers.
const (
	jpegSOI  = 0xD8
	jpegEOI  = 0xD9
	jpegSOS  = 0xDA
	jpegAPP0 = 0xE0
	jpegAPP1 = 0xE1
	jpegAPP2 = 0xE2
	jpegAdob = 0xEE
	jpegAPPn = 0xEF
	jpegCOM  = 0xFE
)

// stripJPEG copies the image without EXIF, XMP, comments and anything after its end, keeping the
// colour profile and the rotation. It returns nil when the file is cut off or malformed.
func stripJPEG(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xFF || b[1] != jpegSOI {
		return nil
	}
	orientation := 0
	var out bytes.Buffer
	for i := 2; i+1 < len(b); {
		if b[i] != 0xFF {
			return nil
		}
		m := b[i+1]
		switch {
		case m == 0xFF: // fill byte
			i++
			continue
		case m == jpegEOI:
			res := append([]byte{0xFF, jpegSOI}, orientationSegment(orientation)...)
			res = append(res, out.Bytes()...)
			return append(res, 0xFF, jpegEOI)
		case m == 0x01 || (m >= 0xD0 && m <= 0xD7): // markers without data
			out.Write(b[i : i+2])
			i += 2
			continue
		}
		if i+4 > len(b) {
			return nil
		}
		end := i + 2 + int(binary.BigEndian.Uint16(b[i+2:]))
		if end < i+4 || end > len(b) {
			return nil
		}
		data := b[i+4 : end]
		if m == jpegAPP1 && orientation == 0 {
			orientation = exifOrientation(data)
		}
		if keepSegment(m, data) {
			out.Write(b[i:end])
		}
		i = end
		if m != jpegSOS {
			continue
		}
		// Compressed data runs until the next real marker (FF00 is an escaped FF, D0–D7 are restarts).
		for i+1 < len(b) && (b[i] != 0xFF || b[i+1] == 0 || (b[i+1] >= 0xD0 && b[i+1] <= 0xD7)) {
			i++
		}
		out.Write(b[end:i])
	}
	return nil
}

func keepSegment(marker byte, data []byte) bool {
	switch {
	case marker == jpegAPP0:
		return bytes.HasPrefix(data, []byte("JFIF\x00"))
	case marker == jpegAPP2:
		return bytes.HasPrefix(data, []byte("ICC_PROFILE\x00"))
	case marker == jpegAdob:
		return bytes.HasPrefix(data, []byte("Adobe"))
	case marker == jpegCOM, marker >= jpegAPP0 && marker <= jpegAPPn:
		return false
	}
	return true
}

const exifHeader = "Exif\x00\x00"

// exifOrientation reads the rotation (1–8) from an EXIF segment, or 0.
func exifOrientation(seg []byte) int {
	tiff, ok := bytes.CutPrefix(seg, []byte(exifHeader))
	if !ok || len(tiff) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int64(bo.Uint32(tiff[4:]))
	if ifd+2 > int64(len(tiff)) {
		return 0
	}
	entries := tiff[ifd+2:]
	for n := int(bo.Uint16(tiff[ifd:])); n > 0 && len(entries) >= 12; n-- {
		if bo.Uint16(entries) == 0x0112 {
			if v := int(bo.Uint16(entries[8:])); v >= 1 && v <= 8 {
				return v
			}
			return 0
		}
		entries = entries[12:]
	}
	return 0
}

// orientationSegment is an EXIF segment holding only the rotation; nothing when the photo is upright.
func orientationSegment(o int) []byte {
	if o <= 1 {
		return nil
	}
	// Big-endian TIFF, one directory entry: tag 0x0112 (orientation), type short, count 1, value o.
	data := []byte(exifHeader + "MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00")
	data = append(data, byte(o), 0, 0, 0, 0, 0, 0)                                    //nolint:gosec // o is 1–8
	seg := binary.BigEndian.AppendUint16([]byte{0xFF, jpegAPP1}, uint16(len(data)+2)) //nolint:gosec // 32 bytes
	return append(seg, data...)
}

const pngSignature = "\x89PNG\r\n\x1a\n"

// pngKeep are the optional chunks that change how the picture looks; the others (text, EXIF, time) go.
var pngKeep = map[string]bool{"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true, "sBIT": true, "pHYs": true, "bKGD": true}

// stripPNG copies the image without metadata and anything after its end, or returns nil when it is malformed.
func stripPNG(b []byte) []byte {
	if !bytes.HasPrefix(b, []byte(pngSignature)) {
		return nil
	}
	out := []byte(pngSignature)
	for rest := b[len(pngSignature):]; len(rest) >= 12; {
		size := int64(binary.BigEndian.Uint32(rest)) + 12
		if size > int64(len(rest)) {
			return nil
		}
		typ := string(rest[4:8])
		// An uppercase first letter means the chunk is needed to show the image.
		if (typ[0] >= 'A' && typ[0] <= 'Z') || pngKeep[typ] {
			out = append(out, rest[:size]...)
		}
		if typ == "IEND" {
			return out
		}
		rest = rest[size:]
	}
	return nil
}
