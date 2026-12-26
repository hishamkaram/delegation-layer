// Package taskdirectory decides whether Codex started in the task directory.
package taskdirectory

import (
	"os"
	"path/filepath"
)

// Matcher reports whether a directory Codex named is the task directory. It
// accepts another path to that directory, such as the one macOS reports for a
// directory opened under /System/Volumes/Data.
func Matcher(task string) func(reported string) bool {
	return func(reported string) bool {
		if !filepath.IsAbs(reported) {
			return false
		}
		if reported == task {
			return true
		}
		reportedInfo, reportedErr := os.Stat(reported)
		taskInfo, taskErr := os.Stat(task)
		return reportedErr == nil && taskErr == nil && os.SameFile(reportedInfo, taskInfo)
	}
}
