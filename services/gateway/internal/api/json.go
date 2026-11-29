package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
)

type imageJSON struct {
	ID               string            `json:"id"`
	BlobDigest       string            `json:"blob_digest"`
	SizeBytes        int64             `json:"size_bytes"`
	ContentType      string            `json:"content_type"`
	OriginalFilename string            `json:"original_filename"`
	Tags             map[string]string `json:"tags"`
	Status           string            `json:"status"`
	Width            int32             `json:"width,omitempty"`
	Height           int32             `json:"height,omitempty"`
	// EXIF metadata: always present, null when the file lacks it.
	TakenAt         *string           `json:"taken_at"`
	Latitude        *float64          `json:"latitude"`
	Longitude       *float64          `json:"longitude"`
	ProcessingError string            `json:"processing_error,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	Links           map[string]string `json:"links"`
}

func toJSON(img *catalogv1.Image) imageJSON {
	self := "/v1/images/" + img.GetId()
	links := map[string]string{"self": self, "content": self + "/content"}
	if img.GetThumbnailDigest() != "" {
		links["thumbnail"] = self + "/thumbnail"
	}
	t := img.GetTags()
	if t == nil {
		t = map[string]string{}
	}
	x := img.GetExif()
	if x == nil { // not processed yet: every EXIF field is null
		x = &catalogv1.ExifMetadata{}
	}
	return imageJSON{
		ID:               img.GetId(),
		BlobDigest:       img.GetBlobDigest(),
		SizeBytes:        img.GetSizeBytes(),
		ContentType:      img.GetContentType(),
		OriginalFilename: img.GetOriginalFilename(),
		Tags:             t,
		Status:           statusName(img.GetStatus()),
		Width:            img.GetWidth(),
		Height:           img.GetHeight(),
		TakenAt:          takenAt(x),
		Latitude:         x.Latitude,
		Longitude:        x.Longitude,
		ProcessingError:  img.GetProcessingError(),
		CreatedAt:        img.GetCreateTime().AsTime(),
		UpdatedAt:        img.GetUpdateTime().AsTime(),
		Links:            links,
	}
}

// takenAt renders the camera's local time as ISO 8601, with the UTC
// offset appended when the file recorded one: "2024-05-01T14:30:00+05:45".
func takenAt(x *catalogv1.ExifMetadata) *string {
	if x == nil || x.TakenAt == nil {
		return nil
	}
	s := x.GetTakenAt()
	if x.TakenAtUtcOffsetMinutes != nil {
		off := x.GetTakenAtUtcOffsetMinutes()
		sign := '+'
		if off < 0 {
			sign, off = '-', -off
		}
		s += fmt.Sprintf("%c%02d:%02d", sign, off/60, off%60)
	}
	return &s
}

func statusName(s catalogv1.ProcessingStatus) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "PROCESSING_STATUS_"))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

// httpError is an error that already knows its HTTP representation.
type httpError struct {
	status     int
	code       string
	message    string
	violations []connectx.FieldViolation
}

func (e *httpError) Error() string { return e.message }

func badRequest(msg string) error {
	return &httpError{status: http.StatusBadRequest, code: "invalid_argument", message: msg}
}

// bodyError classifies errors that happen while reading an upload.
func bodyError(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return &httpError{status: http.StatusRequestEntityTooLarge, code: "too_large", message: "request body too large"}
	}
	return err
}

var codeToStatus = map[connect.Code]int{
	connect.CodeInvalidArgument:    http.StatusBadRequest,
	connect.CodeNotFound:           http.StatusNotFound,
	connect.CodeAlreadyExists:      http.StatusConflict,
	connect.CodeFailedPrecondition: http.StatusUnprocessableEntity,
	connect.CodeResourceExhausted:  http.StatusRequestEntityTooLarge,
	connect.CodeUnavailable:        http.StatusServiceUnavailable,
	connect.CodeDeadlineExceeded:   http.StatusGatewayTimeout,
	connect.CodeCanceled:           http.StatusBadRequest,
	connect.CodeUnauthenticated:    http.StatusUnauthorized,
	connect.CodePermissionDenied:   http.StatusForbidden,
	connect.CodeUnimplemented:      http.StatusNotImplemented,
}

// writeError renders any error as {"error": {...}}.
func (a *API) writeError(w http.ResponseWriter, r *http.Request, err error) {
	he := &httpError{status: http.StatusInternalServerError, code: "internal", message: "internal error"}
	var ce *connect.Error
	switch {
	case errors.As(err, &he):
	case errors.As(err, &ce):
		if status, ok := codeToStatus[ce.Code()]; ok {
			he = &httpError{status: status, code: ce.Code().String(), message: ce.Message(), violations: connectx.FieldViolations(err)}
		}
	}
	if he.status >= 500 {
		a.log.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	}
	type body struct {
		Code       string                    `json:"code"`
		Message    string                    `json:"message"`
		Violations []connectx.FieldViolation `json:"violations,omitempty"`
	}
	writeJSON(w, he.status, map[string]body{"error": {he.code, he.message, he.violations}})
}
