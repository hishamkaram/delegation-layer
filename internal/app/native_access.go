package app

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

type NativeAccessArguments struct {
	DevicePath              bool
	DevicePathEnabled       bool
	PermissionDefaultPolicy string
}

func registerNativeAccessFlags(fs *flag.FlagSet, a *Arguments) {
	switch a.Command {
	case "context", "dispatch", "resolve", "continue", "providers", "models":
		fs.BoolVar(&a.NativeAccess.DevicePath, "device-path", false, "select an explicitly authorized account filesystem path")
	}
	if a.Command == "context" {
		fs.BoolVar(&a.NativeAccess.DevicePathEnabled, "device-path-enabled", false, "enable versioned device path contexts during explicit root setup")
	}
	if a.Command == "dispatch" {
		fs.StringVar(&a.NativeAccess.PermissionDefaultPolicy, "permission-default-policy", "", "Native Gateway permission default policy")
	}
}

func finalizeNativeAccessArguments(fs *flag.FlagSet, a *Arguments) error {
	policy := a.NativeAccess.PermissionDefaultPolicy
	if policy == "" {
		return nil
	}
	if policy != task.GatewayPermissionPolicyV2 {
		return errors.New("unsupported Native permission default policy")
	}
	requested := ""
	fs.Visit(func(value *flag.Flag) {
		if value.Name == "permission" {
			requested = a.Config.Permission
		}
	})
	a.Config.PermissionIntent = &task.PermissionIntent{Policy: policy, Requested: requested}
	resolved, err := task.ResolveRequestedPermission(task.TaskConfig{PermissionIntent: a.Config.ClonePermissionIntent()})
	if err != nil {
		return err
	}
	a.Config.Permission = resolved.Permission
	return nil
}

func validateNativeAccessArguments(a Arguments) error {
	if a.NativeAccess.PermissionDefaultPolicy != "" && (a.Command != "dispatch" || a.Connector.ExpectedRoot == "" || a.Connector.OriginFile == "" || a.ResumeTask != "") {
		return errors.New("permission default policy requires fresh guarded Gateway dispatch")
	}
	if a.NativeAccess.DevicePath && connectorWorkspace(a.Connector) != nil {
		return errors.New("device path and workspace constraint are mutually exclusive")
	}
	if a.NativeAccess.DevicePathEnabled && (a.Command != "context" || (a.Connector.Action != "initialize" && a.Connector.Action != "enable-connector")) {
		return errors.New("device path activation requires explicit root initialize or enable-connector")
	}
	return nil
}

func nativeAccessExecutableFeatures() []string {
	return []string{task.DeviceFilesystemFeature, task.BytePathContextFeature, task.GatewayPermissionDefaultFeature}
}
