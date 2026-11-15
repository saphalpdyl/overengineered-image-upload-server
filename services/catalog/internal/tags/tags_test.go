package tags

import (
	"strings"
	"testing"
)

func TestValidateAccepts(t *testing.T) {
	ok := map[string]string{
		"camera.model":  "X-T5",
		"Project/Alpha": "Q3 launch",
		"label":         "",
		"geo:lat":       "27.7172",
		"カテゴリ":          "風景",
		"Camera.Model":  "case-sensitive, distinct key",
	}
	if v := Validate(ok); len(v) != 0 {
		t.Fatalf("unexpected violations: %v", v)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]map[string]string{
		"empty key":           {"": "v"},
		"leading punctuation": {".x": "v"},
		"space in key":        {"a b": "v"},
		"equals in key":       {"a=b": "v"},
		"long key":            {strings.Repeat("k", MaxKeyLen+1): "v"},
		"long value":          {"k": strings.Repeat("v", MaxValueLen+1)},
		"control char":        {"k": "a\nb"},
		"invalid utf8":        {"k": "\xff"},
	}
	for name, in := range cases {
		if v := Validate(in); len(v) == 0 {
			t.Errorf("%s: expected a violation", name)
		}
	}
}

func TestValidateTooMany(t *testing.T) {
	in := map[string]string{}
	for i := range MaxTags + 1 {
		in["k"+strings.Repeat("x", i)] = ""
	}
	if v := Validate(in); len(v) == 0 {
		t.Fatal("expected too-many-tags violation")
	}
}

func TestApply(t *testing.T) {
	cur := map[string]string{"a": "1", "b": "2"}
	next, v := Apply(cur, map[string]string{"b": "20", "c": "3"}, []string{"a", "missing"})
	if len(v) != 0 {
		t.Fatal(v)
	}
	if len(next) != 2 || next["b"] != "20" || next["c"] != "3" {
		t.Fatalf("got %v", next)
	}
	if cur["a"] != "1" {
		t.Fatal("Apply modified its input")
	}
}

func TestApplyConflict(t *testing.T) {
	if _, v := Apply(nil, map[string]string{"a": "1"}, []string{"a"}); len(v) == 0 {
		t.Fatal("expected conflict")
	}
}

func TestApplyLimit(t *testing.T) {
	cur := map[string]string{}
	for i := range MaxTags {
		cur["k"+strings.Repeat("x", i)] = ""
	}
	if _, v := Apply(cur, map[string]string{"new": ""}, nil); len(v) == 0 {
		t.Fatal("expected limit violation")
	}
	if _, v := Apply(cur, map[string]string{"k": "changed"}, nil); len(v) != 0 {
		t.Fatalf("overwriting at the limit should be fine: %v", v)
	}
}
