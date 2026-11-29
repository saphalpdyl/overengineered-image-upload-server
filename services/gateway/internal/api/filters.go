package api

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
)

const (
	wallClock = "2006-01-02T15:04:05"
	dateOnly  = "2006-01-02"
)

// exifFilters parses the EXIF query parameters of GET /v1/images:
//
//	taken_from=2024-05-01            inclusive lower bound (date or date-time)
//	taken_to=2024-05-31              inclusive upper bound; a bare date covers the whole day
//	has_location=true|false
//	bbox=min_lon,min_lat,max_lon,max_lat   (GeoJSON order)
//
// Times are compared with the camera's local wall-clock time, because
// that is what EXIF records.
func exifFilters(q url.Values, req *catalogv1.ListImagesRequest) error {
	if v := q.Get("taken_from"); v != "" {
		t, _, err := parseWhen(v)
		if err != nil {
			return badRequest("taken_from: " + err.Error())
		}
		req.TakenFrom = proto.String(t.Format(wallClock))
	}
	if v := q.Get("taken_to"); v != "" {
		t, isDate, err := parseWhen(v)
		if err != nil {
			return badRequest("taken_to: " + err.Error())
		}
		// Inclusive "to" becomes an exclusive "before".
		if isDate {
			t = t.AddDate(0, 0, 1)
		} else {
			t = t.Add(time.Second)
		}
		req.TakenBefore = proto.String(t.Format(wallClock))
	}
	if req.TakenFrom != nil && req.TakenBefore != nil && *req.TakenFrom >= *req.TakenBefore {
		return badRequest("taken_from must not be after taken_to")
	}
	if v := q.Get("has_location"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return badRequest("has_location must be true or false")
		}
		req.HasLocation = &b
	}
	if v := q.Get("bbox"); v != "" {
		box, err := parseBBox(v)
		if err != nil {
			return badRequest("bbox: " + err.Error())
		}
		req.Bbox = box
	}
	return nil
}

func parseWhen(v string) (t time.Time, isDate bool, err error) {
	if t, err = time.Parse(dateOnly, v); err == nil {
		return t, true, nil
	}
	if t, err = time.Parse(wallClock, v); err == nil {
		return t, false, nil
	}
	return t, false, fmt.Errorf("%q must look like 2024-05-01 or 2024-05-01T14:30:00", v)
}

func parseBBox(v string) (*catalogv1.BoundingBox, error) {
	parts := strings.Split(v, ",")
	if len(parts) != 4 {
		return nil, fmt.Errorf("want min_lon,min_lat,max_lon,max_lat")
	}
	var n [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", p)
		}
		n[i] = f
	}
	// Ranges and min_lat <= max_lat are enforced by protovalidate in catalog.
	return &catalogv1.BoundingBox{MinLongitude: n[0], MinLatitude: n[1], MaxLongitude: n[2], MaxLatitude: n[3]}, nil
}
