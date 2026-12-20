package commandinput

// FilesystemArguments are local public CLI inputs. Remote selectors are mapped
// to a saved local approval by the connector, never interpreted as raw argv.
type FilesystemArguments struct {
	Operation   string
	RequestFile string
}
