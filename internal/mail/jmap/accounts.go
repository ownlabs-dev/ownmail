package jmap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// account is a mailbox the signed-in one reaches.
type account struct {
	box    *config.Mailbox
	own    bool
	rights config.Rights
	// reader is the signed-in storage id when the mailbox keeps a read
	// state per reader (a shared mailbox), else "".
	reader string
}

func (a account) id() string  { return a.box.StorageID }
func (a account) sid() string { return a.box.StorageID }

// may tells whether the account allows writing.
func (a account) mayWrite() bool { return a.rights.Has(config.Write) }

// maySeen: changing the own read state needs only read in a shared
// mailbox.
func (a account) maySeen() bool { return a.mayWrite() || a.reader != "" }

// accounts lists the own mailbox first, then those it reaches with read.
func (h *Handler) accounts(s *session) []account {
	out := []account{{box: s.me, own: true, rights: config.AllRights}}
	for _, a := range s.dir.Access(s.me.StorageID) {
		if !a.Rights.Has(config.Read) {
			continue
		}
		acc := account{box: a.Mailbox, rights: a.Rights}
		if a.Mailbox.NoSignIn() {
			acc.reader = s.me.StorageID
		}
		out = append(out, acc)
	}
	return out
}

// account resolves an account id of the request.
func (c *call) account(id string) (account, error) {
	if id == "" {
		return account{}, errInvalidArgs("accountId is required")
	}
	for _, a := range c.h.accounts(c.s) {
		if a.id() == id {
			return a, nil
		}
	}
	return account{}, errAccountNotFound
}

// mailState is the state string of an account's mail (Email, Mailbox,
// Thread): the mailbox's creation, its epoch and its change counter.
func mailState(st storage.MailState) string {
	return strconv.FormatInt(st.Created.Unix(), 36) + "-" + strconv.FormatInt(st.Epoch, 36) + "-" + strconv.FormatInt(st.ModSeq, 10)
}

// parseMailState returns the change counter of a state string made for st
// (ok false: another mailbox, epoch or not a state).
func parseMailState(st storage.MailState, s string) (int64, bool) {
	prefix := strconv.FormatInt(st.Created.Unix(), 36) + "-" + strconv.FormatInt(st.Epoch, 36) + "-"
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func (c *call) mailStateOf(a account) (storage.MailState, error) {
	return c.h.o.Backend.Store().MailStateOf(c.ctx, a.sid())
}

func hashState(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

// Ids of mail programs. Folder and message ids are row ids with a prefix,
// so ids of one kind never look like another.
func folderJID(rowID string) string { return "f" + rowID }
func emailJID(rowID string) string  { return "e" + rowID }

func folderRow(id string) (string, bool) {
	r, ok := strings.CutPrefix(id, "f")
	return r, ok && validID(id)
}

func emailRow(id string) (string, bool) {
	r, ok := strings.CutPrefix(id, "e")
	return r, ok && validID(id)
}

// decode reads method arguments into v.
func decode(args json.RawMessage, v any) error {
	if err := json.Unmarshal(args, v); err != nil {
		return errInvalidArgs("the arguments are not valid: %s", cut(err.Error(), 200))
	}
	return nil
}

// ids resolves "#creation id" references to created ids.
func (c *call) resolveID(id string) string {
	if k, ok := strings.CutPrefix(id, "#"); ok {
		if v, ok := c.created[k]; ok {
			return v
		}
	}
	return id
}

// setError is a SetError (RFC 8620, 5.3).
type setError struct {
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Properties  []string `json:"properties,omitempty"`
	// ExistingID names the object an alreadyExists error is about.
	ExistingID string `json:"existingId,omitempty"`
}

func notFound() *setError { return &setError{Type: "notFound"} }

func invalidProps(desc string, props ...string) *setError {
	return &setError{Type: "invalidProperties", Description: desc, Properties: props}
}

func forbidden(desc string) *setError { return &setError{Type: "forbidden", Description: desc} }

// setResponse is the response of every /set.
type setResponse struct {
	AccountID    string               `json:"accountId"`
	OldState     *string              `json:"oldState"`
	NewState     string               `json:"newState"`
	Created      map[string]any       `json:"created"`
	Updated      map[string]any       `json:"updated"`
	Destroyed    []string             `json:"destroyed"`
	NotCreated   map[string]*setError `json:"notCreated"`
	NotUpdated   map[string]*setError `json:"notUpdated"`
	NotDestroyed map[string]*setError `json:"notDestroyed"`
}

func newSetResponse(accountID, oldState string) *setResponse {
	return &setResponse{AccountID: accountID, OldState: &oldState, Created: map[string]any{}, Updated: map[string]any{},
		Destroyed: []string{}, NotCreated: map[string]*setError{}, NotUpdated: map[string]*setError{}, NotDestroyed: map[string]*setError{}}
}

// tidy turns empty maps into null, as clients expect.
func (r *setResponse) MarshalJSON() ([]byte, error) {
	out := map[string]any{"accountId": r.AccountID, "oldState": r.OldState, "newState": r.NewState}
	put := func(k string, n int, v any) {
		if n == 0 {
			out[k] = nil
		} else {
			out[k] = v
		}
	}
	put("created", len(r.Created), r.Created)
	put("updated", len(r.Updated), r.Updated)
	put("destroyed", len(r.Destroyed), r.Destroyed)
	put("notCreated", len(r.NotCreated), r.NotCreated)
	put("notUpdated", len(r.NotUpdated), r.NotUpdated)
	put("notDestroyed", len(r.NotDestroyed), r.NotDestroyed)
	return json.Marshal(out)
}

// setArgs are the arguments of every /set.
type setArgs struct {
	AccountID string                                `json:"accountId"`
	IfInState *string                               `json:"ifInState"`
	Create    map[string]json.RawMessage            `json:"create"`
	Update    map[string]map[string]json.RawMessage `json:"update"`
	Destroy   []string                              `json:"destroy"`
}

func (a *setArgs) check() error {
	if len(a.Create)+len(a.Update)+len(a.Destroy) > maxObjectsInSet {
		return &methodError{Type: "requestTooLarge", Description: "at most " + strconv.Itoa(maxObjectsInSet) + " objects in one /set"}
	}
	return nil
}

// getArgs are the arguments of every /get.
type getArgs struct {
	AccountID  string    `json:"accountId"`
	IDs        *[]string `json:"ids"`
	Properties *[]string `json:"properties"`
}

// changesArgs are the arguments of every /changes.
type changesArgs struct {
	AccountID  string `json:"accountId"`
	SinceState string `json:"sinceState"`
	MaxChanges *int   `json:"maxChanges"`
}

type changesResponse struct {
	AccountID      string   `json:"accountId"`
	OldState       string   `json:"oldState"`
	NewState       string   `json:"newState"`
	HasMoreChanges bool     `json:"hasMoreChanges"`
	Created        []string `json:"created"`
	Updated        []string `json:"updated"`
	Destroyed      []string `json:"destroyed"`
}

func queryChangesUnsupported(_ *call, _ json.RawMessage) (any, error) {
	return nil, errCannotCalc
}

// props filters an object to the properties asked for (nil: all); id is
// always there.
func props(obj map[string]any, want *[]string) map[string]any {
	if want == nil {
		return obj
	}
	out := map[string]any{"id": obj["id"]}
	for _, p := range *want {
		if v, ok := obj[p]; ok {
			out[p] = v
		}
	}
	return out
}
