package result

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(c commandinput.ConnectorArguments) error {
	if c.Action == "save" {
		if c.HasGuards() {
			return errors.New("result save does not accept connector guards")
		}
		if c.DescriptorFile == "" || !filepath.IsAbs(c.OutputFile) || filepath.Clean(c.OutputFile) != c.OutputFile || filepath.Base(c.OutputFile) == "." || c.OutputFile == string(filepath.Separator) {
			return errors.New("result save requires expected descriptor and an absolute clean output file path")
		}
		return nil
	}
	if c.Action != "read" || c.DescriptorFile == "" || c.Offset < 0 || c.ResultLimit < 1 || c.ResultLimit > 65536 {
		return errors.New("result read requires expected descriptor, nonnegative offset and limit 1..65536")
	}
	return nil
}
