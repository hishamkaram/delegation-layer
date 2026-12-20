// Package launchplist renders the fixed-purpose launchd invocation.
package launchplist

import (
	"bytes"
	"encoding/xml"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

func Label(name string, request guiupgrade.Request) string {
	return name + ".upgrade." + request.Invocation
}

func Render(name, locator string, request guiupgrade.Request) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString("<plist version=\"1.0\"><dict><key>Label</key>")
	servicedef.WriteXMLString(&b, Label(name, request))
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, argument := range []string{request.Executable, "gateway", "upgrade", "--root", request.Root, "--profile", request.Profile, "--accept-execution-policy-removal", "--json", "--gui-upgrade-request", locator} {
		servicedef.WriteXMLString(&b, argument)
	}
	b.WriteString("</array><key>EnvironmentVariables</key><dict><key>PATH</key>")
	servicedef.WriteXMLString(&b, request.RuntimePATH)
	b.WriteString("</dict><key>WorkingDirectory</key>")
	servicedef.WriteXMLString(&b, request.Profile)
	b.WriteString("<key>RunAtLoad</key><true/><key>KeepAlive</key><false/><key>AbandonProcessGroup</key><true/><key>StandardOutPath</key><string>/dev/null</string><key>StandardErrorPath</key><string>/dev/null</string></dict></plist>\n")
	return b.Bytes()
}
