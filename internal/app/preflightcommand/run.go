package preflightcommand

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	requestbuilder "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Run(a commandinput.Values, options func() admissionstatic.StaticOptions) (controlresponse.Envelope, int, error) {
	response := controlresponse.New("preflight")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	_, cwd, err := config.ValidateDirectories(root, a.Cwd)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	static := options()
	interactive, defaulted, _ := interactionmode.NewTask{
		Interactive: a.Config.Interactive, Omitted: a.InteractionOmitted, ProviderDefault: static.Catalog.DefaultInteractive(a.Provider),
	}.Settle()
	a.Config.Interactive = interactive
	response.InteractionMode = interactionmode.Of(a.Config.Interactive)
	request, err := requestbuilder.BuildRequest(strings.Repeat("0", 32), strings.Repeat("1", 32), a.Provider, cwd, a.Config, []byte("preflight"), nil)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	if defaulted {
		if err = interactionmode.CheckDefault(request, static.Catalog.ValidateRequest); err != nil {
			return commandfailure.Result(response, err, 2)
		}
	}
	observed, err := admissionstatic.Preflight(static, root, request)
	return result(response, observed, err)
}
