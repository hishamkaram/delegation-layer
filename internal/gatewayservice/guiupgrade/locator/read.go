// Package locator validates a child request locator against its selected profile.
package locator

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/invocation"
)

// Read accepts only the fixed private locator under the selected profile.
// Request contents never certify invocation provenance.
func Read(locator, profile string) (guiupgrade.Request, error) {
	view := invocation.Inspect(profile)
	var empty guiupgrade.Request
	id := filepath.Base(filepath.Dir(locator))
	if !guiupgrade.InvocationID(id) || locator != filepath.Join(view.Record(id), "request.json") {
		return empty, guiupgrade.ErrRecord
	}
	for _, directory := range []string{profile, view.Path()} {
		if err := guijournal.Directory(directory); err != nil {
			return empty, err
		}
	}
	return view.Request(id)
}
