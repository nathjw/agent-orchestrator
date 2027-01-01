package domain

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const AOMergeSource = "ao.pr.merged"

var mergeRepository = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9_.-]+){2,}$`)
var mergeCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func ValidMergeCommit(sha string) bool { return mergeCommit.MatchString(sha) }

// MergeRepository drops transport credentials and folds provider path case.
// The host is part of the scope so equally named forks cannot share a cursor.
func MergeRepository(remote string) string {
	r, err := ParseRepositoryIdentity(remote)
	if err != nil {
		return ""
	}
	scope := strings.ToLower(r.Host + "/" + r.Namespace + "/" + r.Name)
	if !mergeRepository.MatchString(scope) {
		return ""
	}
	return scope
}

func MergePRLink(scope string, number int64) string {
	host, _, _ := strings.Cut(scope, "/")
	path := "/pull/"
	if RepositoryProvider(host) == "gitlab" {
		path = "/-/merge_requests/"
	}
	return "https://" + scope + path + strconv.FormatInt(number, 10)
}

// AOMergeLayer is frozen before submission. Only an explicit response to
// that submission can authorize filling in a missing merge commit later.
type AOMergeLayer struct {
	Repository, URL, Head, Branch, BranchDigest, Title, Action string
	Number, Layer                                              int64
}

// AOMergeRead identifies a successful submission awaiting provider details.
// Its lifetime is independent of the session and local PR record.
type AOMergeRead struct {
	ID, Number            int64
	Repository, URL, Head string
	Retry                 bool
}

type AOMergeEvent struct {
	AOMergeLayer
	Sequence, Confirmation, ActionID int64
	Commit                           string
	AutomationOrigin                 bool
	OccurredAt                       time.Time
}
