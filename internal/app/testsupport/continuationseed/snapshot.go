// Package continuationseed proves an unchanged data-only fixture before removal.
package continuationseed

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// This is permission to remove one exact historical DATA seed created without
// actors. It grants no lifetime closure and never applies to public-created IDs.
type Snapshot struct {
	root, id, payload string
	snapshot          inventory
}

func Capture(td *taskdir.TaskDir, payload string) (Snapshot, error) {
	root := filepath.Dir(filepath.Dir(td.Dir))
	snapshot, err := readInventory(root, td.TaskID, payload, false)
	return Snapshot{root: root, id: td.TaskID, payload: payload, snapshot: snapshot}, err
}

func (p Snapshot) Check(td *taskdir.TaskDir) error {
	if td == nil || p.root == "" || p.id != td.TaskID || td.Dir != filepath.Join(p.root, "tasks", p.id) {
		return taskfault.ErrIdentityMismatch
	}
	current, err := readInventory(p.root, p.id, p.payload, false)
	if err != nil {
		return err
	}
	if !sameInventory(p.snapshot, current) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

type entry struct {
	info os.FileInfo
	sha  string
}

type inventory struct {
	root, tasks, task os.FileInfo
	rootRecord        entry
	files             map[string]entry
}

func sameFile(a, b entry) bool {
	return os.SameFile(a.info, b.info) && a.info.Mode() == b.info.Mode() &&
		a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime()) && a.sha == b.sha
}

func sameInventory(a, b inventory) bool {
	if !os.SameFile(a.root, b.root) || !os.SameFile(a.tasks, b.tasks) || !os.SameFile(a.task, b.task) ||
		!sameFile(a.rootRecord, b.rootRecord) || len(a.files) != len(b.files) {
		return false
	}
	for name, original := range a.files {
		current, found := b.files[name]
		if !found || !sameFile(original, current) {
			return false
		}
	}
	return true
}

func readInventory(root, id, payload string, outputDirectory bool) (snapshot inventory, resultErr error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || recordid.ValidateTaskID(id) != nil {
		return snapshot, taskfault.ErrIdentityMismatch
	}
	rootFD, err := openFile(nil, root, true)
	if err != nil {
		return snapshot, err
	}
	defer func() { resultErr = errors.Join(resultErr, rootFD.Close()) }()
	snapshot.rootRecord, err = readRootRecord(rootFD)
	if err != nil {
		return snapshot, err
	}
	tasks, err := openFile(rootFD, "tasks", true)
	if err != nil {
		return snapshot, err
	}
	defer func() { resultErr = errors.Join(resultErr, tasks.Close()) }()
	taskFD, err := openFile(tasks, id, true)
	if err != nil {
		return snapshot, err
	}
	defer func() { resultErr = errors.Join(resultErr, taskFD.Close()) }()
	snapshot.files, err = readTaskData(taskFD, payload, outputDirectory)
	if err != nil {
		return snapshot, err
	}
	if err = checkFile(rootFD, tasks, "tasks", true); err != nil {
		return snapshot, err
	}
	if err = checkFile(tasks, taskFD, id, true); err != nil {
		return snapshot, err
	}
	snapshot.root, err = rootFD.Stat()
	if err != nil {
		return snapshot, err
	}
	named, err := os.Lstat(root)
	if err != nil || !os.SameFile(snapshot.root, named) {
		return snapshot, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	snapshot.tasks, err = tasks.Stat()
	if err == nil {
		snapshot.task, err = taskFD.Stat()
	}
	return snapshot, err
}

func readRootRecord(rootFD *os.File) (entry, error) {
	record, err := openFile(rootFD, "root.json", false)
	if err != nil {
		return entry{}, err
	}
	stamp, readErr := readFile(rootFD, record, "root.json")
	return stamp, errors.Join(readErr, record.Close())
}

func readTaskData(taskFD *os.File, payload string, outputDirectory bool) (map[string]entry, error) {
	allowed := map[string]bool{
		".admission.lock": false, ".run.lock": false, "brief.md": false, "task.json": false, "meta.json": false,
		"provider.start": false, "provider.started.json": false, "provider.exit": false,
		"provider.ref.json": false, "outcome.json": false, "raw": true,
	}
	if _, collision := allowed[payload]; collision || payload == "" || filepath.Base(payload) != payload {
		return nil, task.ErrEvidenceFault
	}
	allowed[payload] = false // Basename comes from the validated registered-predicate outcome.
	if outputDirectory {
		allowed["provider-output"] = true // PrepareLaunchFiles creates it; the no-actor writer never fills it.
	}
	files := make(map[string]entry)
	return files, readDirectory(taskFD, "", allowed, files)
}

func readDirectory(parent *os.File, prefix string, allowed map[string]bool, files map[string]entry) error {
	entries, err := parent.ReadDir(-1)
	if err != nil {
		return err
	}
	if len(entries) != len(allowed) {
		return fmt.Errorf("%w: unexpected historical seed inventory: %v", task.ErrEvidenceFault, entries)
	}
	for _, entry := range entries {
		directory, accepted := allowed[entry.Name()]
		if !accepted {
			return fmt.Errorf("%w: unexpected historical seed entry %s%s", task.ErrEvidenceFault, prefix, entry.Name())
		}
		file, openErr := openFile(parent, entry.Name(), directory)
		if openErr != nil {
			return openErr
		}
		stamp, readErr := readFile(parent, file, entry.Name())
		if readErr == nil && directory {
			children := map[string]bool{}
			if entry.Name() == "raw" {
				children = map[string]bool{"stdout": false, "stderr": false}
			}
			readErr = readDirectory(file, entry.Name()+"/", children, files)
		}
		if err := errors.Join(readErr, file.Close()); err != nil {
			return err
		}
		files[prefix+entry.Name()] = stamp
	}
	return nil
}

func openFile(parent *os.File, name string, directory bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if directory {
		flags |= unix.O_DIRECTORY
	}
	var fd int
	var err error
	if parent == nil {
		fd, err = unix.Open(name, flags, 0)
	} else if name != "" && name != "." && name != ".." && filepath.Base(name) == name {
		fd, err = unix.Openat(int(parent.Fd()), name, flags, 0)
	} else {
		return nil, task.ErrEvidenceFault
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, unix.Close(fd))
	}
	if err := checkFile(parent, file, name, directory); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func checkFile(parent, file *os.File, name string, directory bool) error {
	var held, named unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return err
	}
	if privatestat.Check(&held, os.Geteuid(), directory) != privatestat.Accepted || (!directory && held.Nlink != 1) {
		return task.ErrEvidenceFault
	}
	if parent == nil {
		return nil
	}
	if err := unix.Fstatat(int(parent.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if held.Dev != named.Dev || held.Ino != named.Ino || held.Mode != named.Mode {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func readFile(parent, file *os.File, name string) (entry, error) {
	before, err := file.Stat()
	if err != nil {
		return entry{}, err
	}
	stamp := entry{info: before}
	if !before.IsDir() {
		digest := sha256.New()
		if _, err = io.Copy(digest, file); err != nil {
			return stamp, err
		}
		stamp.sha = fmt.Sprintf("%x", digest.Sum(nil))
	}
	if err = checkFile(parent, file, name, before.IsDir()); err != nil {
		return stamp, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return stamp, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return stamp, nil
}
