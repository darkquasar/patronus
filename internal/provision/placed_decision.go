package provision

import "sort"

// Zero-fetch reinstall (IM-19): a placed package whose recorded digests still
// match on disk is up to date and nothing is obtained; a file with no recorded
// digest, an absent file or a mismatching digest requires acquisition. The
// decision is pure data so the planner can take it before touching any seam.

// Reacquisition reasons.
const (
	ReacquireUnrecorded = "unrecorded" // the record carries no digest for the file
	ReacquireAbsent     = "absent"     // the file is not on disk
	ReacquireMismatch   = "mismatch"   // the on-disk digest differs from the record
	ReacquireNoRecord   = "no-record"  // nothing is recorded for the package
)

// RecordedFile is one placed file as the installation record lists it.
type RecordedFile struct {
	Path   string
	SHA256 string
}

// Reacquire names a file that needs acquisition and why.
type Reacquire struct {
	Path   string
	Reason string
}

// ReinstallDecision is the outcome: UpToDate means no acquisition occurs.
type ReinstallDecision struct {
	UpToDate bool
	Acquire  []Reacquire
}

// DecideReinstall compares recorded digests with observed on-disk digests
// (path to "sha256:..." for present files; absent paths are omitted). An
// empty record never counts as up to date.
func DecideReinstall(recorded []RecordedFile, observed map[string]string) ReinstallDecision {
	if len(recorded) == 0 {
		return ReinstallDecision{Acquire: []Reacquire{{Reason: ReacquireNoRecord}}}
	}
	var acquire []Reacquire
	for _, r := range recorded {
		got, ok := observed[r.Path]
		reason := ""
		switch {
		case r.SHA256 == "":
			reason = ReacquireUnrecorded
		case !ok || got == "":
			reason = ReacquireAbsent
		case got != r.SHA256:
			reason = ReacquireMismatch
		}
		if reason != "" {
			acquire = append(acquire, Reacquire{Path: r.Path, Reason: reason})
		}
	}
	sort.Slice(acquire, func(i, j int) bool { return acquire[i].Path < acquire[j].Path })
	return ReinstallDecision{UpToDate: len(acquire) == 0, Acquire: acquire}
}
