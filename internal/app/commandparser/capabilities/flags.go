package capabilities

import (
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
}

func Validate(positional []string, provider string) error {
	if err := command.NoPositional("capabilities", positional); err != nil {
		return err
	}
	return config.ValidateProvider(provider)
}
