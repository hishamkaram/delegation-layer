package model

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/capabilities"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Models.ExpectedRoot, "expected-root", "", "expected opaque root context token")
	fs.StringVar(&a.Models.WorkspaceFile, "expected-workspace-file", "", "absolute regular file containing the exact approved path workspace token")
	fs.StringVar(&a.Models.RelativePath, "relative-project", "", "project selection beneath the approved workspace")
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
	fs.StringVar(&a.Cwd, "cwd", "", "working directory (default: current directory)")
}

func validateSelection(a commandinput.Values) error {
	if a.NativeAccess.DevicePath {
		if err := taskdigest.ValidateSHA256(a.Models.ExpectedRoot); err != nil {
			return errors.New("device models requires --expected-root")
		}
		if a.Models.WorkspaceFile != "" || a.Models.RelativePath != "" || !filepath.IsAbs(a.Cwd) {
			return errors.New("device models requires --cwd ABS without a workspace selection")
		}
		return nil
	}
	if !a.Models.Requested() {
		return nil
	}
	if err := taskdigest.ValidateSHA256(a.Models.ExpectedRoot); err != nil {
		return errors.New("scoped models requires --expected-root")
	}
	if !filepath.IsAbs(a.Models.WorkspaceFile) || a.Models.RelativePath == "" {
		return errors.New("scoped models requires --expected-workspace-file ABS and --relative-project")
	}
	return nil
}

func Validate(a commandinput.Values, positional []string) error {
	if a.Cwd != "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("models --cwd must be absolute")
	}
	if err := validateSelection(a); err != nil {
		return err
	}
	return capabilities.Validate("models", positional, a.Provider)
}
