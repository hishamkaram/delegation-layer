package origininventory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/originadmission"
)

type Entry struct {
	Receipt     *connectorselect.Receipt  `json:"receipt,omitempty"`
	TaskID      string                    `json:"task_id"`
	Resolution  string                    `json:"resolution"`
	Origin      *taskorigin.GatewayOrigin `json:"origin,omitempty"`
	SpecSHA256  string                    `json:"spec_sha256,omitempty"`
	BriefSHA256 string                    `json:"brief_sha256,omitempty"`
}

type Page struct {
	Entries             []Entry `json:"entries"`
	NextCursor          string  `json:"next_cursor,omitempty"`
	Complete            bool    `json:"complete"`
	MembershipSHA256    string  `json:"membership_sha256"`
	CompletenessReceipt string  `json:"completeness_receipt,omitempty"`
}

func ValidateQuery(cursor string, limit int) error {
	if limit < 1 || limit > 200 {
		return errors.New("inventory limit must be between 1 and 200")
	}
	if cursor != "" {
		return recordid.ValidateTaskID(cursor)
	}
	return nil
}

func CompletenessToken(state originadmission.Record, membership string) (string, error) {
	return recordcodec.Digest(struct {
		State      originadmission.Record `json:"state"`
		Membership string                 `json:"membership"`
	}{state, membership})
}

// Only the sorted union of names survives collection. The flags preserve the
// requirement that an observed refusal must still exist when its ID is read.
type Member struct {
	ID      string
	Refusal bool
}

func Union(ids, refusals []Member) []Member {
	ids = append(ids, refusals...)
	slices.SortFunc(ids, func(a, b Member) int { return strings.Compare(a.ID, b.ID) })
	union := ids[:0]
	for _, id := range ids {
		if len(union) > 0 && union[len(union)-1].ID == id.ID {
			union[len(union)-1].Refusal = union[len(union)-1].Refusal || id.Refusal
		} else {
			union = append(union, id)
		}
	}
	clear(ids[len(union):])
	return union
}

// Digest reproduces MarshalCanonical([]Entry)
// exactly, including json.Marshal's HTML escaping and the final newline.
type Digest struct {
	hash    hash.Hash
	started bool
}

func (d *Digest) Append(entry Entry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	prefix := "["
	if d.started {
		prefix = ","
	}
	if _, err = io.WriteString(d.hash, prefix); err != nil {
		return err
	}
	d.started = true
	_, err = d.hash.Write(data)
	return err
}

func (d *Digest) Finish() (string, error) {
	tail := "]\n"
	if !d.started {
		tail = "[]\n"
	}
	if _, err := io.WriteString(d.hash, tail); err != nil {
		return "", err
	}
	return hex.EncodeToString(d.hash.Sum(nil)), nil
}

func NewDigest() *Digest { return &Digest{hash: sha256.New()} }

// Builder retains only one bounded page. Callers continue hashing the full
// membership, including entries outside that page, before Finish.
type Builder struct {
	page   Page
	cursor string
	limit  int
}

func NewPage(cursor string, limit int) *Builder {
	return &Builder{page: Page{Entries: []Entry{}}, cursor: cursor, limit: limit}
}

func (p *Builder) Visit(entry Entry) error {
	if entry.TaskID <= p.cursor {
		return nil
	}
	if len(p.page.Entries) == p.limit {
		p.page.NextCursor = p.page.Entries[len(p.page.Entries)-1].TaskID
		return nil
	}
	p.page.Entries = append(p.page.Entries, entry)
	return nil
}

func (p *Builder) Finish(state originadmission.Record, membership string) (Page, error) {
	result := p.page
	var err error
	result.MembershipSHA256 = membership
	result.Complete = result.NextCursor == ""
	if result.Complete {
		result.CompletenessReceipt, err = CompletenessToken(state, membership)
	}
	return result, err
}
