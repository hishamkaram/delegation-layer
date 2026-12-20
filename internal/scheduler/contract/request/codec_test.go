package request_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func TestRequestRequiresExactlyOneProviderSelection(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		auto     bool
		valid    bool
	}{
		{name: "auto", auto: true, valid: true},
		{name: "explicit provider", provider: "claude:print", valid: true},
		{name: "auto and provider", provider: "claude:print", auto: true},
		{name: "neither", provider: ""},
		{name: "unstructured provider", provider: "claude"},
		{name: "uppercase provider", provider: "Claude:print"},
	}
	for _, testCase := range cases {
		request := schedulerequest.Request{Provider: testCase.provider, Auto: testCase.auto, CanonicalCwd: "/work"}
		_, err := schedulerequest.MarshalRequest(request)
		if (err == nil) != testCase.valid {
			t.Errorf("%s: err=%v, want valid=%v", testCase.name, err, testCase.valid)
		}
	}
}

func TestAutoRequestPreservesOmittedOptions(t *testing.T) {
	request := schedulerequest.Request{Auto: true, CanonicalCwd: "/work"}
	encoded, err := schedulerequest.MarshalRequest(request)
	if err != nil {
		t.Fatalf("auto request rejected: %v", err)
	}
	if want := `{"auto":true,"canonical_cwd":"/work","config":{}}` + "\n"; string(encoded) != want {
		t.Fatalf("encoded %q, want %q: no provider, mode, or budget may be chosen", encoded, want)
	}
	decoded, err := schedulerequest.DecodeRequest(encoded)
	if err != nil || !reflect.DeepEqual(decoded, request) {
		t.Fatalf("decoded %+v err=%v, want %+v", decoded, err, request)
	}
}

func TestRequestRejectsNoncanonicalCwdAndInteractive(t *testing.T) {
	for _, cwd := range []string{"", " ", "work", "/work/", "/work/../other", "/work/./x", "/wo\x00rk"} {
		request := schedulerequest.Request{Auto: true, CanonicalCwd: cwd}
		if _, err := schedulerequest.MarshalRequest(request); err == nil {
			t.Errorf("cwd %q accepted", cwd)
		}
	}
	interactive := schedulerequest.Request{Auto: true, CanonicalCwd: "/work", Config: taskrequest.TaskConfig{Interactive: true}}
	if _, err := schedulerequest.MarshalRequest(interactive); err == nil {
		t.Fatal("interactive request accepted")
	}
}

func TestRequestEncodingIsBoundedToOneControlRecord(t *testing.T) {
	request := schedulerequest.Request{Auto: true, CanonicalCwd: "/work", Config: taskrequest.TaskConfig{Model: strings.Repeat("m", controlrecord.MaxControlRecordSize)}}
	if _, err := schedulerequest.MarshalRequest(request); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized request err=%v, want ErrControlRecordTooBig", err)
	}
}

func TestDecodeRequestAcceptsOnlyCanonicalStoredBytes(t *testing.T) {
	encoded, err := schedulerequest.MarshalRequest(selectionfixture.Legacy())
	if err != nil {
		t.Fatalf("request rejected: %v", err)
	}
	decoded, err := schedulerequest.DecodeRequest(encoded)
	if err != nil || !reflect.DeepEqual(decoded, selectionfixture.Legacy()) {
		t.Fatalf("round trip %+v err=%v", decoded, err)
	}
	refused := map[string]string{
		"reordered keys":     `{"canonical_cwd":"/work","auto":true,"config":{}}` + "\n",
		"missing newline":    `{"auto":true,"canonical_cwd":"/work","config":{}}`,
		"indented":           "{\n \"auto\": true,\n \"canonical_cwd\": \"/work\",\n \"config\": {}\n}\n",
		"unknown field":      `{"auto":true,"canonical_cwd":"/work","config":{},"budget_nanos":1}` + "\n",
		"missing config":     `{"auto":true,"canonical_cwd":"/work"}` + "\n",
		"duplicate key":      `{"auto":true,"auto":true,"canonical_cwd":"/work","config":{}}` + "\n",
		"invalid selection":  `{"canonical_cwd":"/work","config":{}}` + "\n",
		"prior session":      `{"auto":true,"canonical_cwd":"/work","config":{},"prior_session":{}}` + "\n",
		"interactive config": `{"auto":true,"canonical_cwd":"/work","config":{"interactive":true}}` + "\n",
	}
	for name, data := range refused {
		if _, err := schedulerequest.DecodeRequest([]byte(data)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
