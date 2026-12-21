package prooffixture

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// DirectoryBarrier records directory barriers and fails the
// barrier of one directory.
type DirectoryBarrier struct {
	faultfixture.BaseFaultInjector

	target   string
	failure  string
	barriers []string
}

func (f *DirectoryBarrier) OnDirBarrier(path string) error {
	f.barriers = append(f.barriers, path)
	if path == f.target {
		return errors.New(f.failure)
	}
	return nil
}

func FailDirectory(target string) *DirectoryBarrier {
	return &DirectoryBarrier{target: target, failure: "injected control directory barrier failure"}
}
func (f *DirectoryBarrier) Barriers() []string { return slices.Clone(f.barriers) }

func FailTaskDirectory(target string) *DirectoryBarrier {
	return &DirectoryBarrier{target: target, failure: "injected task directory barrier failure"}
}
func (f *DirectoryBarrier) Recover() { f.target = "" }
func (f *DirectoryBarrier) Clear()   { f.barriers = nil }

// laterBarrier fails one directory's barrier after letting pass go by.
type laterBarrier struct {
	faultfixture.BaseFaultInjector
	target string
	pass   int
}

func (f *laterBarrier) OnDirBarrier(path string) error {
	if path != f.target {
		return nil
	}
	if f.pass > 0 {
		f.pass--
		return nil
	}
	return errors.New("injected later directory barrier failure")
}

func FailAfter(target string, pass int) *laterBarrier {
	return &laterBarrier{target: target, pass: pass}
}
