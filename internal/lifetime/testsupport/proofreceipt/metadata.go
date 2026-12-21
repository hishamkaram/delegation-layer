//go:build linux || darwin

package proofreceipt

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func populateNativeProofIdentities(t *testing.T, receipt *Receipt) {
	t.Helper()
	kernel, err := nativeProofKernel(t.TempDir())
	if err != nil {
		t.Fatalf("read native kernel identity: %v", err)
	}
	receipt.PrimitiveReceipt.HostKernel = kernel
	revision := os.Getenv(nativeProofRevisionEnv)
	packageHash := os.Getenv(nativeProofPackageHashEnv)
	gateHash := os.Getenv(nativeProofGateHashEnv)
	if !isNativeProofRevision(revision) || !isNativeProofDigest(packageHash) || !isNativeProofDigest(gateHash) {
		t.Fatal("native proof source identity is missing or malformed")
	}
	receipt.PrimitiveReceipt.Source = nativeSourceIdentity{
		Revision: revision, PackageSHA256: packageHash, GateSHA256: gateHash,
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve native proof test binary: %v", err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatalf("resolve installed native proof test binary: %v", err)
	}
	info, err := os.Stat(executable)
	if err != nil {
		t.Fatalf("observe native proof test binary metadata: %v", err)
	}
	if !filepath.IsAbs(executable) || !info.Mode().IsRegular() || info.Size() <= 0 {
		t.Fatal("native proof test binary metadata is invalid")
	}
	receipt.PrimitiveReceipt.Binary = nativeBinaryIdentity{
		Name: filepath.Base(executable), Path: executable, SizeBytes: info.Size(), GoVersion: runtime.Version(),
	}
	receipt.setStage("identities-populated")
}

func nativeProofKernel(workDir string) (string, error) {
	command := exec.Command("uname", "-sr")
	command.Dir = workDir
	output, err := command.Output()
	if err != nil {
		return "", err
	}
	kernel := strings.TrimSpace(string(output))
	if len(kernel) == 0 || len(kernel) > 128 {
		return "", fmt.Errorf("kernel identity has invalid length")
	}
	for _, char := range kernel {
		if !strings.ContainsRune(" .-_0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", char) {
			return "", fmt.Errorf("kernel identity contains an unsupported character")
		}
	}
	return kernel, nil
}
