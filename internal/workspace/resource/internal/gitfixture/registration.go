package gitfixture

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
)

type sourceJournal interface {
	RecordSource(context.Context, gitrepocontract.Source) error
	Source(context.Context) (gitrepocontract.Source, error)
}

func RecordSource(t *testing.T, resource sourceJournal, source gitrepocontract.Source) {
	t.Helper()
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if got, err := resource.Source(t.Context()); err != nil || got != source {
		t.Fatalf("source=%+v err=%v", got, err)
	}
	badSource := source
	badSource.BaseOID = strings.Repeat("a", 39)
	if err := resource.RecordSource(t.Context(), badSource); err == nil {
		t.Fatal("invalid source OID was accepted")
	}
}

type checkoutJournal interface {
	RecordCheckout(context.Context, gitrepocontract.Checkout) error
	Checkout(context.Context) (gitrepocontract.Checkout, error)
}

func RecordCheckout(t *testing.T, resource checkoutJournal, source gitrepocontract.Source) gitrepocontract.Checkout {
	t.Helper()
	checkoutPath := filepath.Join(t.TempDir(), "checkout")
	checkout := gitrepocontract.Checkout{Source: source, CheckoutPath: checkoutPath, Workdir: checkoutPath, AdminDir: filepath.Join(checkoutPath, "admin"), AdminBacklink: filepath.Join(checkoutPath, "admin")}
	if err := resource.RecordCheckout(t.Context(), checkout); err != nil {
		t.Fatal(err)
	}
	if got, err := resource.Checkout(t.Context()); err != nil || got != checkout {
		t.Fatalf("checkout=%+v err=%v", got, err)
	}
	return checkout
}

type registrationJournal interface {
	Request() registrationcontract.ResourceRequest
	RecordRegistration(context.Context, registrationcontract.Registration) error
	Registration(context.Context) (registrationcontract.Registration, error)
}

func RecordRegistration(t *testing.T, resource registrationJournal, source gitrepocontract.Source, checkout gitrepocontract.Checkout) {
	t.Helper()
	registration := registrationcontract.Registration{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID,
		SourceRoot: source.Root, CommonDir: source.CommonDir, GitDir: source.GitDir,
		AdminDir: checkout.AdminDir, AdminBacklink: checkout.AdminBacklink,
		CheckoutPath: checkout.CheckoutPath, CanonicalCwd: checkout.Workdir,
		RelativeCwd: source.RelativeCwd, BaseOID: source.BaseOID, ObjectFormat: source.ObjectFormat,
		BaseRef: "HEAD", ContainerIdentity: locationcontract.DirectoryIdentity{Device: 1, Inode: 2}, CheckoutIdentity: locationcontract.DirectoryIdentity{Device: 3, Inode: 4},
	}
	if err := resource.RecordRegistration(t.Context(), registration); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.Registration(t.Context()); err != nil {
		t.Fatal(err)
	}
}
