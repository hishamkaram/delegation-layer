package capabilities

import (
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
}

func Validate(name string, positional []string, provider string) error {
	if err := command.NoPositional(name, positional); err != nil {
		return err
	}
	return command.Provider(provider)
}
