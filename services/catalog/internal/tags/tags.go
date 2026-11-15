// Package tags validates user-supplied key/value tags on image records.
//
// Rules:
//   - at most MaxTags tags per record
//   - keys: 1-128 chars, start with a letter or digit, then letters, digits
//     or _ . : / -  (no '=', which separates key and value in list filters)
//   - values: 0-256 chars, no control characters (empty values are fine,
//     so a tag can act as a simple label)
//
// Keys are case-sensitive: users choose their own conventions.
package tags

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
)

const (
	MaxTags     = 50
	MaxKeyLen   = 128
	MaxValueLen = 256
)

var keyPattern = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.:/-]*$`)

// CheckKey returns a description of what is wrong with k, or "".
func CheckKey(k string) string {
	switch n := utf8.RuneCountInString(k); {
	case n == 0:
		return "key must not be empty"
	case n > MaxKeyLen:
		return fmt.Sprintf("key must be at most %d characters", MaxKeyLen)
	case !keyPattern.MatchString(k):
		return "key must start with a letter or digit and contain only letters, digits, _ . : / -"
	}
	return ""
}

// CheckValue returns a description of what is wrong with v, or "".
func CheckValue(v string) string {
	switch {
	case !utf8.ValidString(v):
		return "value must be valid UTF-8"
	case utf8.RuneCountInString(v) > MaxValueLen:
		return fmt.Sprintf("value must be at most %d characters", MaxValueLen)
	case strings.IndexFunc(v, unicode.IsControl) >= 0:
		return "value must not contain control characters"
	}
	return ""
}

// Validate checks every tag and returns all violations (sorted by field).
func Validate(t map[string]string) []connectx.FieldViolation {
	var out []connectx.FieldViolation
	for _, k := range slices.Sorted(maps.Keys(t)) {
		if msg := CheckKey(k); msg != "" {
			out = append(out, connectx.FieldViolation{Field: "tags." + k, Description: msg})
		} else if msg := CheckValue(t[k]); msg != "" {
			out = append(out, connectx.FieldViolation{Field: "tags." + k, Description: msg})
		}
	}
	if len(t) > MaxTags {
		out = append(out, connectx.FieldViolation{Field: "tags", Description: fmt.Sprintf("at most %d tags allowed, got %d", MaxTags, len(t))})
	}
	return out
}

// Apply returns current with removals then upserts applied, plus any
// violations. current is not modified.
func Apply(current, upsert map[string]string, remove []string) (map[string]string, []connectx.FieldViolation) {
	violations := Validate(upsert)
	for _, k := range remove {
		if _, ok := upsert[k]; ok {
			violations = append(violations, connectx.FieldViolation{Field: "remove." + k, Description: "key is both set and removed"})
		}
	}
	if len(violations) > 0 {
		return nil, violations
	}
	next := maps.Clone(current)
	if next == nil {
		next = map[string]string{}
	}
	for _, k := range remove {
		delete(next, k)
	}
	maps.Copy(next, upsert)
	if len(next) > MaxTags {
		return nil, []connectx.FieldViolation{{Field: "tags", Description: fmt.Sprintf("update would leave %d tags; at most %d allowed", len(next), MaxTags)}}
	}
	return next, nil
}
