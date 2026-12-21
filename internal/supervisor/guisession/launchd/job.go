package launchd

import (
	"bytes"
	"encoding/xml"
	"errors"
)

const (
	labelPrefix = "delegate.gui-session."
	// HelperMode is the delegate-run argument that runs the session helper.
	HelperMode = "--gui-session-helper"
)

func Label(nonce string) string { return labelPrefix + nonce }

// RenderJob describes the one-shot helper: it runs once at load, is never
// restarted, and launchd leaves the owner it starts running after it exits.
// No SessionCreate key: the job joins the existing GUI security session.
func RenderJob(label, runner, requestDir string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\"><dict><key>Label</key>")
	err := writeXMLString(&b, label)
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, argument := range []string{runner, HelperMode, requestDir} {
		err = errors.Join(err, writeXMLString(&b, argument))
	}
	b.WriteString("</array><key>WorkingDirectory</key><string>/</string>")
	b.WriteString("<key>RunAtLoad</key><true/><key>KeepAlive</key><false/><key>AbandonProcessGroup</key><true/>")
	b.WriteString("<key>StandardInPath</key><string>/dev/null</string><key>StandardOutPath</key><string>/dev/null</string><key>StandardErrorPath</key><string>/dev/null</string></dict></plist>\n")
	return b.Bytes(), err
}

func writeXMLString(b *bytes.Buffer, value string) error {
	b.WriteString("<string>")
	err := xml.EscapeText(b, []byte(value))
	b.WriteString("</string>")
	return err
}
