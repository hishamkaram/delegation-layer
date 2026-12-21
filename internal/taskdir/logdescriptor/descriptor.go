package logdescriptor

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

// LogDescriptor describes a raw stream without returning its bytes or a file
// handle. A live stream has a location and availability, never a final digest.
type LogDescriptor struct {
	Path      string `json:"path"`
	Available bool   `json:"available"`
	Sealed    bool   `json:"sealed"`
	Size      *int64 `json:"size,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}

func Sealed(dir string, manifest []rawmanifest.RawManifestEntry) []LogDescriptor {
	descriptors := make([]LogDescriptor, 0, len(manifest))
	for _, entry := range manifest {
		size := entry.Size
		descriptors = append(descriptors, LogDescriptor{
			Path: filepath.Join(dir, entry.Path), Available: true,
			Sealed: true, Size: &size, SHA256: entry.SHA256,
		})
	}
	return descriptors
}

func Stream(dir, name string, seal *exitrecord.ProviderExitRecord) LogDescriptor {
	descriptor := LogDescriptor{Path: filepath.Join(dir, "raw", name)}
	if seal != nil {
		for _, entry := range seal.RawManifest {
			if entry.Path == "raw/"+name {
				size := entry.Size
				descriptor.Sealed, descriptor.Size, descriptor.SHA256 = true, &size, entry.SHA256
				break
			}
		}
	}
	return descriptor
}

// Available finds the observed stream at the expected raw path.
func Available(descriptors []LogDescriptor, dir, stream string) (LogDescriptor, error) {
	for _, descriptor := range descriptors {
		if descriptor.Path == filepath.Join(dir, "raw", stream) && descriptor.Available {
			return descriptor, nil
		}
	}
	return LogDescriptor{}, os.ErrNotExist
}
