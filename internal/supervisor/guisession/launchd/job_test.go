package launchd

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRenderJobIsOneShotGUIJobWithEscapedArguments(t *testing.T) {
	data, err := RenderJob(Label(strings.Repeat("e", 32)), "/opt/a&b/delegate-run", "/state/gui-session/x")
	if err != nil {
		t.Fatal(err)
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	for {
		if _, err = decoder.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("plist is not well-formed XML: %v", err)
		}
	}
	text := string(data)
	for _, want := range []string{
		"<string>/opt/a&amp;b/delegate-run</string><string>" + HelperMode + "</string><string>/state/gui-session/x</string>",
		"<key>RunAtLoad</key><true/>", "<key>KeepAlive</key><false/>", "<key>AbandonProcessGroup</key><true/>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plist lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "SessionCreate") {
		t.Fatal("job must join the existing GUI session, not create one")
	}
}
