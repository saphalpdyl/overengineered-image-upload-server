package connectx

import (
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// FieldViolation describes one invalid field (e.g. a single bad tag).
type FieldViolation struct {
	Field       string `json:"field"`
	Description string `json:"description"`
}

// InvalidArgument returns a CodeInvalidArgument error that carries the
// violations as a google.rpc.BadRequest detail, so they survive the hop
// from catalog to gateway.
func InvalidArgument(msg string, violations ...FieldViolation) error {
	ce := connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
	if len(violations) == 0 {
		return ce
	}
	br := &errdetails.BadRequest{}
	for _, v := range violations {
		br.FieldViolations = append(br.FieldViolations, &errdetails.BadRequest_FieldViolation{
			Field: v.Field, Description: v.Description,
		})
	}
	if d, err := connect.NewErrorDetail(br); err == nil {
		ce.AddDetail(d)
	}
	return ce
}

// FieldViolations extracts violations from an error built by InvalidArgument.
func FieldViolations(err error) []FieldViolation {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var out []FieldViolation
	for _, d := range ce.Details() {
		msg, err := d.Value()
		if err != nil {
			continue
		}
		if br, ok := msg.(*errdetails.BadRequest); ok {
			for _, fv := range br.GetFieldViolations() {
				out = append(out, FieldViolation{Field: fv.GetField(), Description: fv.GetDescription()})
			}
		}
	}
	return out
}
