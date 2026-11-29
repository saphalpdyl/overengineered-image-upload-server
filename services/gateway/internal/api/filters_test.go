package api

import (
	"net/url"
	"testing"

	"google.golang.org/protobuf/proto"

	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
)

func TestExifFilters(t *testing.T) {
	q := url.Values{
		"taken_from":   {"2024-05-01"},
		"taken_to":     {"2024-05-31"},
		"has_location": {"true"},
		"bbox":         {"80.0,26.3,88.2,30.5"},
	}
	req := &catalogv1.ListImagesRequest{}
	if err := exifFilters(q, req); err != nil {
		t.Fatal(err)
	}
	want := &catalogv1.ListImagesRequest{
		TakenFrom:   proto.String("2024-05-01T00:00:00"),
		TakenBefore: proto.String("2024-06-01T00:00:00"), // whole of May 31st
		HasLocation: proto.Bool(true),
		Bbox:        &catalogv1.BoundingBox{MinLongitude: 80, MinLatitude: 26.3, MaxLongitude: 88.2, MaxLatitude: 30.5},
	}
	if !proto.Equal(req, want) {
		t.Fatalf("got %v\nwant %v", req, want)
	}
}

func TestExifFiltersDateTimeUpperBoundIsInclusive(t *testing.T) {
	req := &catalogv1.ListImagesRequest{}
	if err := exifFilters(url.Values{"taken_to": {"2024-05-01T14:30:00"}}, req); err != nil {
		t.Fatal(err)
	}
	if got := req.GetTakenBefore(); got != "2024-05-01T14:30:01" {
		t.Fatalf("taken_before = %s", got)
	}
}

func TestExifFiltersRejects(t *testing.T) {
	for name, q := range map[string]url.Values{
		"bad date":     {"taken_from": {"May 1st"}},
		"impossible":   {"taken_to": {"2024-02-30"}},
		"reversed":     {"taken_from": {"2024-06-01"}, "taken_to": {"2024-05-01"}},
		"bad bool":     {"has_location": {"maybe"}},
		"short bbox":   {"bbox": {"1,2,3"}},
		"non-num bbox": {"bbox": {"a,b,c,d"}},
	} {
		if err := exifFilters(q, &catalogv1.ListImagesRequest{}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestTakenAt(t *testing.T) {
	for _, c := range []struct {
		x    *catalogv1.ExifMetadata
		want string
	}{
		{&catalogv1.ExifMetadata{TakenAt: proto.String("2024-05-01T14:30:00")}, "2024-05-01T14:30:00"},
		{&catalogv1.ExifMetadata{TakenAt: proto.String("2024-05-01T14:30:00"), TakenAtUtcOffsetMinutes: proto.Int32(345)}, "2024-05-01T14:30:00+05:45"},
		{&catalogv1.ExifMetadata{TakenAt: proto.String("2024-05-01T14:30:00"), TakenAtUtcOffsetMinutes: proto.Int32(-210)}, "2024-05-01T14:30:00-03:30"},
	} {
		if got := takenAt(c.x); got == nil || *got != c.want {
			t.Errorf("got %v, want %s", got, c.want)
		}
	}
	if takenAt(nil) != nil || takenAt(&catalogv1.ExifMetadata{}) != nil {
		t.Error("missing taken_at must be nil")
	}
}

func TestToJSONUnprocessedImageHasNullExif(t *testing.T) {
	j := toJSON(&catalogv1.Image{Id: "x"}) // no Exif message at all
	if j.TakenAt != nil || j.Latitude != nil || j.Longitude != nil {
		t.Fatalf("got %+v", j)
	}
}
