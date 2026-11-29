package imaging

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"time"
)

// Metadata is the EXIF information kept on an image record. A nil field
// means the file does not contain that information.
type Metadata struct {
	// TakenAt is the date and time the photo was taken, exactly as the
	// camera recorded it. EXIF stores a wall-clock time without a zone, so
	// the value is returned in time.UTC purely as a container: read the
	// fields, do not treat it as an instant.
	TakenAt *time.Time
	// UTCOffsetMinutes is the zone offset for TakenAt, when the file
	// records one (EXIF 2.31 OffsetTime* tags). Set only if TakenAt is.
	UTCOffsetMinutes *int
	// Latitude and Longitude are decimal degrees (south and west are
	// negative). They are either both set or both nil.
	Latitude, Longitude *float64
}

// maxExifBytes caps the EXIF block we look at. JPEG limits APP1 to 64 KiB
// anyway; PNG and WebP chunks could otherwise be arbitrarily large.
const maxExifBytes = 1 << 20

var (
	exifHeader = []byte("Exif\x00\x00")
	pngMagic   = []byte("\x89PNG\r\n\x1a\n")
)

// ExtractMetadata reads the capture time and GPS position from the EXIF
// block of a JPEG, PNG or WebP file. It never fails: missing, partial or
// corrupt metadata simply leaves the corresponding fields nil.
//
// The parser is deliberately small and bounds-checks everything, because
// the input is an untrusted upload. It reads only the three IFDs it needs
// (IFD0, Exif, GPS) and never follows IFD chains, so it cannot loop.
func ExtractMetadata(data []byte) Metadata {
	raw := findExif(data)
	t, ok := parseTIFF(raw)
	if !ok {
		return Metadata{}
	}
	ifd0 := t.ifd(t.first)
	exifIFD := t.subIFD(ifd0, tagExifIFD)
	gpsIFD := t.subIFD(ifd0, tagGPSIFD)

	var md Metadata
	md.TakenAt, md.UTCOffsetMinutes = takenAt(ifd0, exifIFD)
	md.Latitude, md.Longitude = location(t, gpsIFD)
	return md
}

// --- locating the EXIF block -------------------------------------------

func findExif(b []byte) []byte {
	var raw []byte
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8}):
		raw = jpegExif(b)
	case bytes.HasPrefix(b, pngMagic):
		raw = pngExif(b)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		raw = webpExif(b)
	}
	raw = bytes.TrimPrefix(raw, exifHeader) // PNG/WebP usually omit it
	if len(raw) > maxExifBytes {
		return nil
	}
	return raw
}

// jpegExif walks the marker segments before the image data and returns
// the APP1 segment carrying EXIF.
func jpegExif(b []byte) []byte {
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xFF {
			return nil
		}
		m := b[i+1]
		switch {
		case m == 0xFF: // fill byte
			i++
			continue
		case m == 0x01 || (m >= 0xD0 && m <= 0xD8): // markers without a length
			i += 2
			continue
		case m == 0xDA || m == 0xD9: // start of scan / end of image
			return nil
		}
		n := int(binary.BigEndian.Uint16(b[i+2:])) // includes the 2 length bytes
		if n < 2 || i+2+n > len(b) {
			return nil
		}
		seg := b[i+4 : i+2+n]
		if m == 0xE1 && bytes.HasPrefix(seg, exifHeader) {
			return seg
		}
		i += 2 + n
	}
	return nil
}

// pngExif returns the eXIf chunk.
func pngExif(b []byte) []byte {
	i := len(pngMagic)
	for i+12 <= len(b) {
		n := uint64(binary.BigEndian.Uint32(b[i:]))
		if n > uint64(len(b)-i-12) {
			return nil
		}
		switch string(b[i+4 : i+8]) {
		case "eXIf":
			return b[i+8 : i+8+int(n)]
		case "IEND":
			return nil
		}
		i += 12 + int(n)
	}
	return nil
}

// webpExif returns the EXIF chunk of an extended-format WebP.
func webpExif(b []byte) []byte {
	i := 12
	for i+8 <= len(b) {
		n := uint64(binary.LittleEndian.Uint32(b[i+4:]))
		if n > uint64(len(b)-i-8) {
			return nil
		}
		if string(b[i:i+4]) == "EXIF" {
			return b[i+8 : i+8+int(n)]
		}
		i += 8 + int(n) + int(n&1) // chunks are padded to even length
	}
	return nil
}

// --- minimal TIFF reader -----------------------------------------------

const (
	tagDateTime          = 0x0132 // IFD0
	tagExifIFD           = 0x8769 // IFD0
	tagGPSIFD            = 0x8825 // IFD0
	tagDateTimeOriginal  = 0x9003 // Exif IFD
	tagDateTimeDigitized = 0x9004 // Exif IFD
	tagOffsetTime        = 0x9010 // Exif IFD, zone for DateTime
	tagOffsetOriginal    = 0x9011 // Exif IFD, zone for DateTimeOriginal
	tagOffsetDigitized   = 0x9012 // Exif IFD, zone for DateTimeDigitized
	tagGPSLatitudeRef    = 0x0001
	tagGPSLatitude       = 0x0002
	tagGPSLongitudeRef   = 0x0003
	tagGPSLongitude      = 0x0004

	typeASCII    = 2
	typeLong     = 4
	typeRational = 5
	typeIFD      = 13
)

// typeSize is the byte size of each TIFF field type we may encounter.
var typeSize = map[uint16]uint64{
	1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 13: 4,
}

type tiff struct {
	b     []byte
	bo    binary.ByteOrder
	first uint32
}

type field struct {
	typ   uint16
	count uint32
	val   []byte
}

type ifd map[uint16]field

func parseTIFF(b []byte) (tiff, bool) {
	if len(b) < 8 {
		return tiff{}, false
	}
	var bo binary.ByteOrder
	switch string(b[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return tiff{}, false
	}
	return tiff{b: b, bo: bo, first: bo.Uint32(b[4:])}, true
}

// ifd decodes the directory at off. Entries whose values fall outside the
// buffer are skipped. All arithmetic is in uint64 so nothing can overflow.
func (t tiff) ifd(off uint32) ifd {
	size := uint64(len(t.b))
	start := uint64(off) + 2
	if start > size {
		return nil
	}
	n := uint64(t.bo.Uint16(t.b[off:]))
	if start+n*12 > size {
		return nil
	}
	out := make(ifd, n)
	for k := range n {
		e := t.b[start+k*12 : start+k*12+12]
		tag, typ, count := t.bo.Uint16(e), t.bo.Uint16(e[2:]), t.bo.Uint32(e[4:])
		sz, ok := typeSize[typ]
		if !ok {
			continue
		}
		total := sz * uint64(count)
		var val []byte
		if total <= 4 {
			val = e[8 : 8+total]
		} else {
			o := uint64(t.bo.Uint32(e[8:]))
			if o+total > size {
				continue
			}
			val = t.b[o : o+total]
		}
		out[tag] = field{typ: typ, count: count, val: val}
	}
	return out
}

func (t tiff) subIFD(parent ifd, tag uint16) ifd {
	f, ok := parent[tag]
	if !ok || (f.typ != typeLong && f.typ != typeIFD) || f.count < 1 {
		return nil
	}
	return t.ifd(t.bo.Uint32(f.val))
}

func (f field) ascii() string {
	if f.typ != typeASCII {
		return ""
	}
	s, _, _ := strings.Cut(string(f.val), "\x00")
	return strings.TrimSpace(s)
}

func (t tiff) rationals(f field) []float64 {
	if f.typ != typeRational {
		return nil
	}
	out := make([]float64, f.count)
	for i := range out {
		num, den := t.bo.Uint32(f.val[i*8:]), t.bo.Uint32(f.val[i*8+4:])
		if den == 0 {
			return nil
		}
		out[i] = float64(num) / float64(den)
	}
	return out
}

// --- interpreting the tags ---------------------------------------------

// takenAt prefers DateTimeOriginal (shutter press), then DateTimeDigitized,
// then DateTime (which editors often overwrite with the save time).
func takenAt(ifd0, exifIFD ifd) (*time.Time, *int) {
	candidates := []struct{ value, offset field }{
		{exifIFD[tagDateTimeOriginal], exifIFD[tagOffsetOriginal]},
		{exifIFD[tagDateTimeDigitized], exifIFD[tagOffsetDigitized]},
		{ifd0[tagDateTime], exifIFD[tagOffsetTime]},
	}
	for _, c := range candidates {
		// Unknown parts are spaces per the spec, and "0000:00:00 00:00:00"
		// is a common placeholder; both fail to parse and are skipped.
		ts, err := time.Parse("2006:01:02 15:04:05", c.value.ascii())
		if err != nil {
			continue
		}
		if off, ok := parseOffset(c.offset.ascii()); ok {
			return &ts, &off
		}
		return &ts, nil
	}
	return nil, nil
}

// parseOffset parses "+05:45" / "-08:00" into minutes.
func parseOffset(s string) (int, bool) {
	if len(s) != 6 || (s[0] != '+' && s[0] != '-') || s[3] != ':' {
		return 0, false
	}
	h, err1 := strconv.Atoi(s[1:3])
	m, err2 := strconv.Atoi(s[4:6])
	if err1 != nil || err2 != nil || m >= 60 {
		return 0, false
	}
	total := h*60 + m
	if total > 14*60 {
		return 0, false
	}
	if s[0] == '-' {
		total = -total
	}
	return total, true
}

func location(t tiff, gps ifd) (*float64, *float64) {
	lat, ok1 := coordinate(t, gps[tagGPSLatitude], gps[tagGPSLatitudeRef], "N", "S", 90)
	lon, ok2 := coordinate(t, gps[tagGPSLongitude], gps[tagGPSLongitudeRef], "E", "W", 180)
	if !ok1 || !ok2 {
		return nil, nil // half a position is no position
	}
	return &lat, &lon
}

// coordinate converts degrees/minutes/seconds plus a hemisphere reference
// into signed decimal degrees.
func coordinate(t tiff, value, ref field, pos, neg string, limit float64) (float64, bool) {
	dms := t.rationals(value)
	if len(dms) != 3 {
		return 0, false
	}
	deg := dms[0] + dms[1]/60 + dms[2]/3600
	switch strings.ToUpper(ref.ascii()) {
	case pos:
	case neg:
		deg = -deg
	default:
		return 0, false
	}
	if math.IsNaN(deg) || math.Abs(deg) > limit {
		return 0, false
	}
	return deg, true
}
