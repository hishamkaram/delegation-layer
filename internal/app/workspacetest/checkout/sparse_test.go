package checkout_test

import (
	"os"
	"path/filepath"
	"testing"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
)

func TestNativeProvisionFullLinkedSourceUnderSparseMain(t *testing.T) {
	for _, attachment := range []string{"attached", "detached"} {
		t.Run(attachment, func(t *testing.T) {
			lineage, source := nativeSparseSource(t, true, attachment)
			_, registration := lineage.ProvisionedChild(t, filepath.Join(source, "lib"))
			assertNativeSourceInheritance(t, lineage, source, registration, "lib", false)
		})
	}
}

func TestNativeProvisionSparseLinkedSourceUnderFullMain(t *testing.T) {
	for _, attachment := range []string{"attached", "detached"} {
		t.Run(attachment, func(t *testing.T) {
			lineage, source := nativeSparseSource(t, false, attachment)
			_, registration := lineage.ProvisionedChild(t, filepath.Join(source, "docs"))
			assertNativeSourceInheritance(t, lineage, source, registration, "docs", true)
		})
	}
}

func nativeSparseSource(t *testing.T, mainSparse bool, attachment string) (lineagefixture.Repository, string) {
	t.Helper()
	lineage := lineagefixture.New(t)
	for _, directory := range []string{"docs", "lib"} {
		path := filepath.Join(lineage.Main, directory)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		lineagefixture.Write(t, filepath.Join(path, "fixture.txt"), directory+"\n")
	}
	lineage.GitIn(t, lineage.Main, "add", "-A")
	lineage.Commit(t, lineage.Main, "sparse fixture")
	lineage.GitIn(t, lineage.Main, "sparse-checkout", "set", "--cone", "docs")
	if !mainSparse {
		lineage.GitIn(t, lineage.Main, "sparse-checkout", "disable")
	}
	lineage.GitIn(t, lineage.Main, "config", "--worktree", "delegate.fixtureContext", "main")
	source := lineage.LinkedSource(t, filepath.Join(lineage.Root, "source"))
	if mainSparse {
		lineage.GitIn(t, source, "sparse-checkout", "disable")
	} else {
		lineage.GitIn(t, source, "sparse-checkout", "set", "--cone", "docs")
	}
	if attachment == "attached" {
		lineage.GitIn(t, source, "switch", "--quiet", "-c", "fixture-source")
	}
	lineage.GitIn(t, source, "config", "--worktree", "delegate.fixtureContext", "source")
	return lineage, source
}

func assertNativeSourceInheritance(t *testing.T, lineage lineagefixture.Repository, source string, registration registrationcontract.Registration, relative string, sparse bool) {
	t.Helper()
	checkout := registration.CheckoutPath
	if registration.SourceRoot != source || registration.RelativeCwd != relative || registration.CanonicalCwd != filepath.Join(checkout, relative) {
		t.Fatalf("child did not preserve source and mapped subdirectory: %+v", registration)
	}
	wantSparse := "false"
	if sparse {
		wantSparse = "true"
	}
	if got := lineage.GitIn(t, checkout, "config", "--worktree", "--bool", "core.sparseCheckout"); got != wantSparse {
		t.Fatalf("child sparse-checkout = %q, want source value %q", got, wantSparse)
	}
	if got := lineage.GitIn(t, checkout, "config", "--worktree", "delegate.fixtureContext"); got != "source" {
		t.Fatalf("child inherited per-worktree context %q, want source", got)
	}
	if sparse {
		assertPathAbsent(t, filepath.Join(checkout, "lib"))
	} else if data, err := os.ReadFile(filepath.Join(checkout, "lib", "fixture.txt")); err != nil || string(data) != "lib\n" {
		t.Fatalf("full source's lib file missing or changed: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(checkout, "docs", "fixture.txt")); err != nil || string(data) != "docs\n" {
		t.Fatalf("source's docs file missing or changed: %q, %v", data, err)
	}
}
