package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gps = "GPS 13.7563,100.5018"

// jpegPhoto is a phone photo: EXIF with orientation 6 and a location, a comment, and a second image after the end.
func jpegPhoto(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 4)), nil))
	raw := b.Bytes()
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	seg := func(marker byte, data []byte) []byte {
		out := []byte{0xFF, marker, 0, 0}
		binary.BigEndian.PutUint16(out[2:], uint16(len(data)+2))
		return append(out, data...)
	}
	out := append([]byte{}, raw[:2]...)
	out = append(out, seg(0xE1, append(append([]byte("Exif\x00\x00"), tiff...), gps...))...)
	out = append(out, seg(0xFE, []byte(gps))...)
	out = append(out, raw[2:]...)
	return append(out, gps...)
}

func pngPhoto(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 4))))
	raw := b.Bytes()
	chunk := make([]byte, 8, 64)
	binary.BigEndian.PutUint32(chunk, uint32(len(gps)))
	copy(chunk[4:], "tEXt")
	chunk = append(chunk, gps...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	const ihdrEnd = 8 + 25
	out := append([]byte{}, raw[:ihdrEnd]...)
	out = append(out, chunk...)
	return append(out, raw[ihdrEnd:]...)
}

func dataURL(mime string, b []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func TestParseAvatar_stripsMetadata(t *testing.T) {
	a, problem := parseAvatar(dataURL("image/jpeg", jpegPhoto(t)), 1<<20)
	require.Empty(t, problem)
	assert.Equal(t, "image/jpeg", a.contentType)
	assert.Equal(t, ".jpg", a.ext)
	assert.NotContains(t, string(a.data), "GPS", "location removed from EXIF, comments and trailing data")
	_, err := jpeg.Decode(bytes.NewReader(a.data))
	require.NoError(t, err)
	assert.Equal(t, 6, exifOrientation(a.data[6:]), "the photo keeps its rotation")

	p, problem := parseAvatar(dataURL("image/png", pngPhoto(t)), 1<<20)
	require.Empty(t, problem)
	assert.Equal(t, ".png", p.ext)
	assert.NotContains(t, string(p.data), "GPS")
	_, err = png.Decode(bytes.NewReader(p.data))
	require.NoError(t, err)
}

func TestParseAvatar_refused(t *testing.T) {
	img := pngPhoto(t)
	huge := append([]byte{}, img...)
	binary.BigEndian.PutUint32(huge[16:], 60000)
	binary.BigEndian.PutUint32(huge[20:], 60000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	for name, in := range map[string]string{
		"a link":           "https://evil.test/x.png",
		"svg":              dataURL("image/svg+xml", []byte("<svg onload=alert(1)>")),
		"html as png":      dataURL("image/png", []byte("<script>alert(1)</script>")),
		"bad base64":       "data:image/png;base64,***",
		"too large":        dataURL("image/png", append(append([]byte{}, img...), make([]byte, 5000)...)),
		"too many pixels":  dataURL("image/png", huge),
		"truncated jpeg":   dataURL("image/jpeg", jpegPhoto(t)[:200]),
		"truncated chunks": dataURL("image/png", img[:len(img)-20]),
		"empty":            "",
	} {
		t.Run(name, func(t *testing.T) {
			_, problem := parseAvatar(in, 4096)
			assert.NotEmpty(t, problem)
		})
	}
}

// Whatever the bytes, the parser returns; it never panics.
func FuzzParseAvatar(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM\x00\x2a"))
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"))
	f.Fuzz(func(_ *testing.T, b []byte) {
		stripJPEG(b)
		stripPNG(b)
		exifOrientation(b)
		_, _ = parseAvatar(dataURL("image/jpeg", b), 1<<20)
	})
}

func TestParseAvatar_exactLimit(t *testing.T) {
	img := pngPhoto(t)
	_, problem := parseAvatar(dataURL("image/png", img), int64(len(img)))
	assert.Empty(t, problem)
	_, problem = parseAvatar(dataURL("image/png", img), int64(len(img)-1))
	assert.True(t, strings.Contains(problem, "MB"), problem)
}
