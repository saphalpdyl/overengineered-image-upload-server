package imaging

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"math"
	"testing"
	"time"
)

// --- a tiny EXIF writer, so tests do not depend on binary fixtures -------

type entry struct {
	tag, typ uint16
	count    uint32
	data     []byte
}

func asciiEntry(tag uint16, s string) entry {
	b := append([]byte(s), 0)
	return entry{tag, typeASCII, uint32(len(b)), b}
}

func rationalEntry(tag uint16, vals ...[2]uint32) entry {
	b := make([]byte, 0, 8*len(vals))
	for _, v := range vals {
		b = binary.LittleEndian.AppendUint32(b, v[0])
		b = binary.LittleEndian.AppendUint32(b, v[1])
	}
	return entry{tag, typeRational, uint32(len(vals)), b}
}

// writeIFD lays out one directory at offset base followed by its
// out-of-line values. Entries must be sorted by tag.
func writeIFD(base uint32, entries []entry) []byte {
	head := 2 + 12*len(entries) + 4
	var dir, extra []byte
	dir = binary.LittleEndian.AppendUint16(dir, uint16(len(entries)))
	for _, e := range entries {
		dir = binary.LittleEndian.AppendUint16(dir, e.tag)
		dir = binary.LittleEndian.AppendUint16(dir, e.typ)
		dir = binary.LittleEndian.AppendUint32(dir, e.count)
		if len(e.data) <= 4 {
			v := make([]byte, 4)
			copy(v, e.data)
			dir = append(dir, v...)
		} else {
			dir = binary.LittleEndian.AppendUint32(dir, base+uint32(head+len(extra)))
			extra = append(extra, e.data...)
			if len(extra)%2 == 1 {
				extra = append(extra, 0)
			}
		}
	}
	dir = binary.LittleEndian.AppendUint32(dir, 0) // no next IFD
	return append(dir, extra...)
}

// buildTIFF returns a little-endian TIFF block with IFD0 pointing at
// optional Exif and GPS sub-IFDs.
func buildTIFF(ifd0, exifIFD, gpsIFD []entry) []byte {
	ptrs := 0
	if exifIFD != nil {
		ptrs++
	}
	if gpsIFD != nil {
		ptrs++
	}
	// IFD0 sits at offset 8; size it with placeholder pointer entries.
	ifd0Size := len(writeIFD(8, append(append([]entry{}, ifd0...), make([]entry, ptrs)...)))
	next := uint32(8 + ifd0Size)

	var sub []byte
	all := append([]entry{}, ifd0...)
	if exifIFD != nil {
		all = append(all, entry{tagExifIFD, typeLong, 1, binary.LittleEndian.AppendUint32(nil, next)})
		b := writeIFD(next, exifIFD)
		sub, next = append(sub, b...), next+uint32(len(b))
	}
	if gpsIFD != nil {
		all = append(all, entry{tagGPSIFD, typeLong, 1, binary.LittleEndian.AppendUint32(nil, next)})
		sub = append(sub, writeIFD(next, gpsIFD)...)
	}
	out := []byte("II*\x00\x08\x00\x00\x00")
	out = append(out, writeIFD(8, all)...)
	return append(out, sub...)
}

func plainJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withExif inserts an APP1 EXIF segment right after the JPEG SOI marker.
func withExif(t *testing.T, tiffBlock []byte) []byte {
	t.Helper()
	j := plainJPEG(t)
	payload := append(append([]byte{}, exifHeader...), tiffBlock...)
	seg := []byte{0xFF, 0xE1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)
	return append(append(append([]byte{}, j[:2]...), seg...), j[2:]...)
}

// kathmandu: 27°43'1.92" N, 85°19'26.4" E
var (
	latKTM = rationalEntry(tagGPSLatitude, [2]uint32{27, 1}, [2]uint32{43, 1}, [2]uint32{192, 100})
	lonKTM = rationalEntry(tagGPSLongitude, [2]uint32{85, 1}, [2]uint32{19, 1}, [2]uint32{2640, 100})
)

func fullExif(latRef, lonRef string) []byte {
	return buildTIFF(
		[]entry{asciiEntry(tagDateTime, "2025:01:01 00:00:00")},
		[]entry{
			asciiEntry(tagDateTimeOriginal, "2024:05:01 14:30:00"),
			asciiEntry(tagOffsetOriginal, "+05:45"),
		},
		[]entry{asciiEntry(tagGPSLatitudeRef, latRef), latKTM, asciiEntry(tagGPSLongitudeRef, lonRef), lonKTM},
	)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// --- tests ---------------------------------------------------------------

func TestExtractMetadataFull(t *testing.T) {
	md := ExtractMetadata(withExif(t, fullExif("N", "E")))

	want := time.Date(2024, 5, 1, 14, 30, 0, 0, time.UTC)
	if md.TakenAt == nil || !md.TakenAt.Equal(want) {
		t.Fatalf("TakenAt = %v, want %v (DateTimeOriginal must win over DateTime)", md.TakenAt, want)
	}
	if md.UTCOffsetMinutes == nil || *md.UTCOffsetMinutes != 345 {
		t.Fatalf("UTCOffsetMinutes = %v, want 345", md.UTCOffsetMinutes)
	}
	if md.Latitude == nil || !near(*md.Latitude, 27.7172) || md.Longitude == nil || !near(*md.Longitude, 85.324) {
		t.Fatalf("position = %v, %v", md.Latitude, md.Longitude)
	}
}

func TestExtractMetadataSouthWest(t *testing.T) {
	md := ExtractMetadata(withExif(t, fullExif("S", "W")))
	if md.Latitude == nil || !near(*md.Latitude, -27.7172) || !near(*md.Longitude, -85.324) {
		t.Fatalf("position = %v, %v", md.Latitude, md.Longitude)
	}
}

func TestExtractMetadataNoExif(t *testing.T) {
	for name, data := range map[string][]byte{
		"jpeg":    plainJPEG(t),
		"png":     pngOf(t, 4, 4),
		"garbage": []byte("not an image at all"),
		"empty":   nil,
	} {
		if md := ExtractMetadata(data); md != (Metadata{}) {
			t.Errorf("%s: got %+v, want all nil", name, md)
		}
	}
}

func TestExtractMetadataDateOnly(t *testing.T) {
	md := ExtractMetadata(withExif(t, buildTIFF(
		nil, []entry{asciiEntry(tagDateTimeOriginal, "2023:12:31 23:59:59")}, nil,
	)))
	if md.TakenAt == nil || md.TakenAt.Year() != 2023 {
		t.Fatalf("TakenAt = %v", md.TakenAt)
	}
	if md.UTCOffsetMinutes != nil || md.Latitude != nil || md.Longitude != nil {
		t.Fatalf("expected only TakenAt, got %+v", md)
	}
}

func TestExtractMetadataFallsBackToDateTime(t *testing.T) {
	md := ExtractMetadata(withExif(t, buildTIFF(
		[]entry{asciiEntry(tagDateTime, "2020:02:29 08:00:00")},
		[]entry{asciiEntry(tagDateTimeOriginal, "0000:00:00 00:00:00")}, // placeholder
		nil,
	)))
	if md.TakenAt == nil || !md.TakenAt.Equal(time.Date(2020, 2, 29, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("TakenAt = %v", md.TakenAt)
	}
}

func TestExtractMetadataRejectsBadGPS(t *testing.T) {
	cases := map[string][]entry{
		"missing ref":   {latKTM, asciiEntry(tagGPSLongitudeRef, "E"), lonKTM},
		"zero denom":    {asciiEntry(tagGPSLatitudeRef, "N"), rationalEntry(tagGPSLatitude, [2]uint32{1, 0}, [2]uint32{0, 1}, [2]uint32{0, 1}), asciiEntry(tagGPSLongitudeRef, "E"), lonKTM},
		"out of range":  {asciiEntry(tagGPSLatitudeRef, "N"), rationalEntry(tagGPSLatitude, [2]uint32{91, 1}, [2]uint32{0, 1}, [2]uint32{0, 1}), asciiEntry(tagGPSLongitudeRef, "E"), lonKTM},
		"latitude only": {asciiEntry(tagGPSLatitudeRef, "N"), latKTM},
	}
	for name, gps := range cases {
		md := ExtractMetadata(withExif(t, buildTIFF(nil, nil, gps)))
		if md.Latitude != nil || md.Longitude != nil {
			t.Errorf("%s: got %v, %v; want nil", name, *md.Latitude, *md.Longitude)
		}
	}
}

func TestExtractMetadataBadOffsetKeepsTime(t *testing.T) {
	md := ExtractMetadata(withExif(t, buildTIFF(nil, []entry{
		asciiEntry(tagDateTimeOriginal, "2024:05:01 14:30:00"),
		asciiEntry(tagOffsetOriginal, "+25:00"),
	}, nil)))
	if md.TakenAt == nil || md.UTCOffsetMinutes != nil {
		t.Fatalf("got %+v", md)
	}
}

func TestExtractMetadataPNG(t *testing.T) {
	p := pngOf(t, 4, 4)
	block := fullExif("N", "E")
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(block)))
	chunk = append(chunk, "eXIf"...)
	chunk = append(chunk, block...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	// Insert after the IHDR chunk (8-byte signature + 25-byte IHDR).
	data := append(append(append([]byte{}, p[:33]...), chunk...), p[33:]...)

	md := ExtractMetadata(data)
	if md.TakenAt == nil || md.Latitude == nil {
		t.Fatalf("got %+v", md)
	}
}

// Corrupt and hostile EXIF must never panic, hang or allocate wildly.
func TestExtractMetadataHostileInput(t *testing.T) {
	good := withExif(t, fullExif("N", "E"))
	// Every truncation of a valid file.
	for n := range len(good) {
		ExtractMetadata(good[:n])
	}
	// Every single-byte corruption of the EXIF segment.
	for i := 2; i < 2+4+len(exifHeader)+200 && i < len(good); i++ {
		bad := append([]byte{}, good...)
		bad[i] ^= 0xFF
		ExtractMetadata(bad)
	}
	// A tag claiming 2^30 LONG values (overflows 32-bit size math).
	huge := buildTIFF(nil, nil, nil)
	huge = append(huge[:8], writeIFD(8, []entry{{tagDateTime, typeLong, 1 << 30, []byte{1, 2, 3, 4}}})...)
	ExtractMetadata(withExif(t, huge))
	// IFD0 pointing at itself through the Exif pointer.
	loop := []byte("II*\x00\x08\x00\x00\x00")
	loop = append(loop, writeIFD(8, []entry{{tagExifIFD, typeLong, 1, binary.LittleEndian.AppendUint32(nil, 8)}})...)
	ExtractMetadata(withExif(t, loop))
}

func FuzzExtractMetadata(f *testing.F) {
	f.Add(withExif(&testing.T{}, fullExif("N", "E")))
	f.Add(withExif(&testing.T{}, buildTIFF(nil, []entry{asciiEntry(tagDateTimeOriginal, "2024:05:01 14:30:00")}, nil)))
	f.Fuzz(func(t *testing.T, data []byte) {
		md := ExtractMetadata(data)
		if (md.Latitude == nil) != (md.Longitude == nil) {
			t.Fatal("latitude and longitude must be set together")
		}
		if md.UTCOffsetMinutes != nil && md.TakenAt == nil {
			t.Fatal("offset without a time")
		}
		if md.Latitude != nil && (math.Abs(*md.Latitude) > 90 || math.Abs(*md.Longitude) > 180) {
			t.Fatal("coordinates out of range")
		}
	})
}
