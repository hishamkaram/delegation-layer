package contract

import taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"

// RuntimeCapability describes the command-level contract of a launch
// profile's capability probe. VersionArgs is stored contract data that keeps
// capability digests stable; it is never executed, so preflight never depends
// on a version command. HelpArgs are prepended
// before --help (for example, Codex uses ["exec"]); RequiredFlags are the
// flags the adapter puts in its argv. These are requirements, not a release
// manifest.
type RuntimeCapability struct {
	VersionArgs   []string `json:"version_args,omitempty"`
	HelpArgs      []string `json:"help_args,omitempty"`
	RequiredFlags []string `json:"required_flags"`
}

// Description is the bounded metadata exposed by the providers command.
// Discoverable controls whether this registration appears in that response.
// DefaultInteractive is the mode of a new local task whose caller chose none.
// Dispatch and preflight read it, never when a saved task is loaded. It is not
// published: installed Gateways reject unknown fields in the provider list.
type Description struct {
	Interaction        taskinteraction.InteractionCapabilities `json:"interaction"`
	ID                 string                                  `json:"id"`
	SupportedModes     []string                                `json:"supported_modes"`
	SupportedOptions   []string                                `json:"supported_options"`
	RequiredOptions    []string                                `json:"required_options,omitempty"`
	Continuation       ContinuationMode                        `json:"continuation"`
	ReadOnly           ReadOnlyCapability                      `json:"read_only"`
	Runtime            RuntimeCapability                       `json:"runtime"`
	Discoverable       bool                                    `json:"-"`
	ByteCwd            bool                                    `json:"byte_cwd,omitempty"`
	DefaultInteractive bool                                    `json:"-"`
}
