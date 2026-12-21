package objectpath

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func Names(entry manifest.Entry) (string, string) {
	sum := sha256.Sum256([]byte(entry.Path))
	stem := hex.EncodeToString(sum[:]) + "-" + entry.SHA256
	return stem + ".part", stem + ".complete"
}
