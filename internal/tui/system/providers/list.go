package providers

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/providerview"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/capabilities"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/doctor"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/models"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/preflight"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/match"
)

type Backend interface {
	Providers() providerview.Response
	models.Backend
	preflight.Backend
	doctor.Backend
	capabilities.Backend
}

func Load(backend Backend, root, cwd string, page ui.PageRequest) (ui.Page, error) {
	response := backend.Providers()
	result := ui.Page{Summary: "Delegate settings: execution root and explicit project/Team/schedule policy. Provider accounts/settings remain provider-owned.\nScheduler host: use Scheduler status for its root-specific foreground serve arguments. Start it independently; navigation never launches it."}
	result.Entries = append(result.Entries, ui.Entry{ID: "context", Title: "Current context", Subtitle: root, Detail: fmt.Sprintf("Execution root: %s\nProject directory: %s\n\nNo environment or credentials are displayed.", root, cwd)})
	for _, provider := range response.Providers {
		if !match.Fields(page.Search, provider.ID) {
			continue
		}
		result.Entries = append(result.Entries, ui.Entry{ID: provider.ID, Title: provider.ID, Subtitle: strings.Join(provider.SupportedModes, ", "), Detail: fmt.Sprintf("Provider: %s\nDeclared options: %s\nContinuation: %s\n\nCompiled capabilities do not prove authentication or runtime readiness.", provider.ID, strings.Join(provider.SupportedOptions, ", "), provider.Continuation), Actions: actions(backend, root, cwd, provider.ID)})
	}
	return result, nil
}

func actions(backend Backend, root, cwd, id string) []ui.Action {
	catalog := uidefaults.Scoped(root, "models")
	catalog.Provider = id
	catalog.Cwd = cwd
	request := uidefaults.Scoped(root, "preflight")
	request.Provider = id
	request.Cwd = cwd
	diagnostic := uidefaults.Scoped(root, "doctor")
	diagnostic.Provider = id
	diagnostic.Cwd = cwd
	return []ui.Action{doctor.Provider(backend, diagnostic), capabilities.New(backend, id), models.New(backend, catalog), preflight.New(backend, request)}
}
