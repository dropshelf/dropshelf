package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Connector sources (design 2026-10-26 sections 4.1, 6 and 8.4): what an admin connects, who may use
// it, and what changing its scope does to the queries already deployed against it.

// InputError is an admin's input refused, in words the dashboard shows as they are.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// RestrictedGrantError is a drop made visible to everyone while its live version reads a source
// under a grant only restricted or private drops may use (grants addendum 10).
type RestrictedGrantError struct{ Sources []string }

func (e *RestrictedGrantError) Error() string {
	return "this drop's live version reads " + strings.Join(e.Sources, ", ") + " under a grant only restricted or private drops may use"
}

// PublicDropsError is a grant made restricted while public drops' live versions run under it.
// VisibilityAllowed refuses the drop-side flip; this is the grant-side one, which would otherwise
// leave those drops answering every visitor while the admin believes the grant is closed.
type PublicDropsError struct{ Slugs []string }

func (e *PublicDropsError) Error() string {
	return "the live versions of " + strings.Join(e.Slugs, ", ") + ", which everyone may see, run under this grant"
}

// SourceInput is what an admin sends. On create a nil limit is the instance default; on update a nil
// field keeps what the source has. Secret: nil keeps the credential, ${DROPSHELF_CONNECTOR_…} stores a
// reference to the environment, anything else is sealed.
type SourceInput struct {
	Name, Driver string
	Config       []byte
	Secret       *string
	// Grants are who may use the source and what each may read (grants addendum); nil keeps them on
	// an update. GrantsVersion is the version they were read at, so a save over another admin's is a
	// conflict.
	Grants        []store.SourceGrant
	GrantsVersion int64
	CacheDefault  *time.Duration
	CacheMin      *time.Duration
	Timeout       *time.Duration
	MaxRows       *int
	MaxConcurrent *int
	MaxBytes      *int64
}

// TestResult is Test connection: whether the source answered, and what its role can read against
// what the scope admits.
type TestResult struct {
	OK    bool
	Error string
	// Status and Took are what a source that is asked, not read, answered with, and how fast.
	Status    int
	Took      time.Duration
	Relations int
	Covered   int
	// RoleWider is a role that can read more than the scope admits: the role is the hard limit, and
	// the admin may want to narrow its grants.
	RoleWider bool
}

var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Rechecks is the scope re-checks' bookkeeping: one at a time per source, and a wait group shutdown
// and tests can wait on. It is a pointer on Service so that the API's copy of the service and the
// server's share one.
type Rechecks struct {
	// tools is each member's view of each MCP source's tools, kept a while.
	tools toolsCache
	mu    sync.Mutex
	locks map[string]*sync.Mutex
	wg    sync.WaitGroup
	// retries counts the background tries of a source whose last re-check left doubt, and timers
	// holds the one waiting; closed stops new tries once the server shuts down.
	retries map[string]int
	timers  map[string]*time.Timer
	closed  bool
}

var fallbackRechecks = &Rechecks{}

func (s *Service) rechecks() *Rechecks {
	if s.Rechecks != nil {
		return s.Rechecks
	}
	return fallbackRechecks
}

func (s *Service) sourceLock(id string) *sync.Mutex {
	r := s.rechecks()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.locks == nil {
		r.locks = map[string]*sync.Mutex{}
	}
	l := r.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		r.locks[id] = l
	}
	return l
}

// WaitRechecks waits for every scope re-check started so far.
func (s *Service) WaitRechecks() { s.rechecks().wg.Wait() }

// WaitRechecksFor is WaitRechecks with a deadline, for a server shutting down; false when ctx ended
// first.
func (s *Service) WaitRechecksFor(ctx context.Context) bool {
	r := s.rechecks()
	r.mu.Lock()
	r.closed = true
	for _, tm := range r.timers {
		tm.Stop()
	}
	r.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.WaitRechecks()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) invalidate(ctx context.Context, inv connector.Invalidation) {
	var err error
	if s.Invalidate != nil {
		err = s.Invalidate(ctx, inv)
	} else {
		err = connector.Notify(ctx, s.Store, inv)
	}
	if err != nil {
		s.log().Error("a connector invalidation could not be sent", "source", inv.SourceID, "error", err)
	}
}

func (s *Service) needConnectors() error {
	if s.Connectors == nil {
		return errors.New("admin: connectors are off")
	}
	return nil
}

// apply checks in against the defaults, the ceilings and the driver, and writes it onto src. create
// says whether nil limits take the instance defaults or keep src's.
func (s *Service) apply(src *store.ConnectorSource, in SourceInput, create bool) error {
	// A source that had the name before it was kept may keep it; none is made with it or renamed to it.
	if in.Name == connector.DocsSource && src.Name != connector.DocsSource {
		return inputErr("The name %s is kept for the built-in source that reads a drop's own documents.", connector.DocsSource)
	}
	if !sourceName.MatchString(in.Name) {
		return inputErr("A source name is lower-case letters, digits, _ and -, starting with a letter or digit, at most 64 characters.")
	}
	kind, ok := connector.KindForDriver(in.Driver)
	if !ok {
		return inputErr("Driver %q is not one this server has: %s.", in.Driver, strings.Join(connector.SourceDrivers(), ", "))
	}
	// src.Config is still what the source carries: the input is put on it below.
	var stored json.RawMessage
	if !create && src.Kind == kind.Name() {
		stored = src.Config
	}
	// A source turned into another kind of source: what it held was given to the kind it was.
	kindChanged := !create && src.Kind != "" && src.Kind != kind.Name()
	hadGrants := len(src.Grants) > 0
	if err := kind.ValidateSource(in.Driver, in.Config, stored); err != nil {
		return inputErr("%v", err)
	}
	// What is stored is the config as its kind read it, so that what is read back later is what
	// was checked here.
	canon, err := connector.CanonicalConfig(kind, in.Config)
	if err != nil {
		return inputErr("%v", err)
	}
	// A config that says what the stored one says is the stored one: the column writes its keys
	// in its own order, and a save that changes nothing about the connection must not look like
	// one that does.
	if len(stored) > 0 && !kindChanged {
		if was, werr := connector.CanonicalConfig(kind, stored); werr == nil && bytes.Equal(was, canon) {
			canon = stored
		}
	}
	in.Config = canon
	src.Name, src.Driver, src.Kind, src.Config = in.Name, in.Driver, kind.Name(), in.Config
	// A kind may say what its sources need of their credential at this save.
	var need connector.SecretNeed
	if rule, ok := kind.(connector.SecretRule); ok {
		need = rule.SecretFor(in.Config, stored)
	}
	switch {
	case in.Secret != nil && need.None:
		return inputErr("A source that signs in with none takes no credential.")
	case in.Secret != nil && connector.IsSecretRef(*in.Secret) && need.NoRef:
		return inputErr("This source's credential is typed here and sealed; it cannot name an environment variable.")
	case in.Secret != nil && connector.IsSecretRef(*in.Secret):
		if err := connector.CheckSecretRef(*in.Secret); err != nil {
			return inputErr("A credential reference is ${DROPSHELF_CONNECTOR_NAME}, an environment variable whose name starts with DROPSHELF_CONNECTOR_.")
		}
		src.SecretRef, src.SecretSealed = *in.Secret, nil
	case in.Secret != nil:
		if err := kind.ValidateSecret(in.Driver, []byte(*in.Secret)); err != nil {
			return inputErr("%v", err)
		}
		sealed, err := s.Connectors.Sealer().Seal([]byte(*in.Secret))
		if err != nil {
			return err
		}
		src.SecretSealed, src.SecretRef = sealed, ""
	case kindChanged && (need.Typed || (!need.None && kind.SecretRequired())):
		// The credential it has was given to a source of another kind, which would send it
		// elsewhere and in another form.
		return inputErr("Type the credential again: the source is becoming another kind of source.")
	case kindChanged:
		// The new kind asks for none, so none is carried over.
		src.SecretSealed, src.SecretRef = nil, ""
	case need.None:
		// A credential it kept from before is not kept for a source that sends none.
		src.SecretSealed, src.SecretRef = nil, ""
	case need.Typed && create:
		return inputErr("A new source needs its credential.")
	case need.Typed:
		// The one it has was given for another address, or to be sent in another form.
		return inputErr("Type the credential again: the address or the sign-in changed.")
	case create && kind.SecretRequired():
		return inputErr("A new source needs its credential.")
	}
	if kindChanged && in.Grants == nil && hadGrants {
		// What a grant admits is read by the kind: a database's "everything" is not an API's.
		return inputErr("This source is becoming another kind of source, and its grants are read differently there: send the grants it should have, or an empty list for none.")
	}
	if in.Grants != nil || create {
		var stored []store.SourceGrant
		if !create {
			stored = src.Grants
		}
		g, err := validGrants(kind, in.Grants, stored)
		if err != nil {
			return err
		}
		src.Grants = g
	}
	def := s.ConnectorDefaults
	pickD := func(v *time.Duration, cur, dflt time.Duration) time.Duration {
		switch {
		case v != nil:
			return *v
		case create:
			return dflt
		}
		return cur
	}
	pickI := func(v *int, cur, dflt int) int {
		switch {
		case v != nil:
			return *v
		case create:
			return dflt
		}
		return cur
	}
	src.CacheDefault = pickD(in.CacheDefault, src.CacheDefault, def.Cache.D())
	src.CacheMin = pickD(in.CacheMin, src.CacheMin, def.MinCache.D())
	src.Timeout = pickD(in.Timeout, src.Timeout, def.Timeout.D())
	src.MaxRows = pickI(in.MaxRows, src.MaxRows, def.MaxRows)
	src.MaxConcurrent = pickI(in.MaxConcurrent, src.MaxConcurrent, def.MaxConcurrent)
	switch {
	case in.MaxBytes != nil:
		src.MaxBytes = *in.MaxBytes
	case create:
		src.MaxBytes = int64(def.MaxBytes)
	}
	switch {
	case src.MaxRows < 1 || src.MaxRows > config.ConnectorMaxRowsCeiling:
		return inputErr("Max rows is between 1 and %d.", config.ConnectorMaxRowsCeiling)
	case src.MaxBytes < 1 || src.MaxBytes > int64(config.ConnectorMaxBytesCeiling):
		return inputErr("Max bytes is between 1 byte and %s.", config.ConnectorMaxBytesCeiling)
	case src.Timeout < time.Second || src.Timeout > config.ConnectorTimeoutCeiling.D():
		return inputErr("The timeout is between 1s and %s.", config.ConnectorTimeoutCeiling)
	case src.MaxConcurrent < 1 || src.MaxConcurrent > config.ConnectorMaxConcurrentCeiling:
		return inputErr("Max concurrent is between 1 and %d.", config.ConnectorMaxConcurrentCeiling)
	case src.CacheMin <= 0 || src.CacheDefault <= 0:
		return inputErr("Cache times are positive.")
	case src.CacheMin > src.CacheDefault:
		return inputErr("The minimum cache time cannot be longer than the default.")
	}
	return nil
}

func sourceDetails(src *store.ConnectorSource) map[string]any {
	d := map[string]any{"name": src.Name, "driver": src.Driver, "grants": len(src.Grants)}
	// A kind may add where its source calls and how it signs in; never a credential.
	if k, err := connector.KindOf(src); err == nil {
		if e, ok := k.(connector.Eventful); ok {
			for name, v := range e.EventDetails(src) {
				d[name] = v
			}
		}
	}
	return d
}

// maxGrants bounds a source's grants (grants addendum 7).
const maxGrants = 200

// maxNote bounds an admin's note on a grant or a query, in characters.
const maxNote = 500

// validGrants checks a grant list and returns it canonical: emails lowercased, an all grant with no
// entries, an empty policy open and an empty visibility any. settleIDs gives the grants their ids.
//
// A grant whose kind or policy this server does not use (written by another version of dropshelf
// before a rollback, say) is kept as stored: a save of the list sends it back unchanged, and refusing it would leave deleting it, and
// blocking its queries, as the only way to save anything else. Only its note may change, since a
// wider scope would unblock its queries, which is new use. A new or changed grant must use what this
// server uses.
//
// Who a grant is for, its policy, its visibility and its note are checked here for every kind; what
// it admits is for the kind to say, and a kind that takes no grants is sent none.
func validGrants(kind connector.Kind, in, stored []store.SourceGrant) ([]store.SourceGrant, error) {
	granted, takes := kind.(connector.Granted)
	if !takes && len(in) > 0 {
		if kind.Name() == kindMCP {
			return nil, inputErr("An MCP source takes no grants: the server decides what each member may see.")
		}
		return nil, inputErr("A source of this kind takes no grants.")
	}
	same := func(g store.SourceGrant, keep func(old store.SourceGrant) bool) bool {
		for _, old := range stored {
			if g.ID != "" && old.ID == g.ID && old.Kind == g.Kind && old.Value == g.Value {
				return keep(old)
			}
		}
		return false
	}
	if len(in) > maxGrants {
		return nil, inputErr("A source has at most %d grants.", maxGrants)
	}
	out := make([]store.SourceGrant, 0, len(in))
	seen := map[string]bool{}
	for _, g := range in {
		v, err := connector.CanonicalGrant(g.Kind, g.Value)
		var kept *store.SourceGrant
		if err != nil && !connector.KindUsable(g.Kind) && same(g, func(old store.SourceGrant) bool { kept = &old; return true }) {
			v, err = g.Value, nil
		}
		if err != nil {
			return nil, inputErr("%s", err.Error())
		}
		g.Value = v
		key := g.Kind + ":" + g.Value
		if seen[key] {
			return nil, inputErr("%s has two grants; give each grantee one.", key)
		}
		seen[key] = true
		if err := granted.ValidateScope(g); err != nil {
			return nil, inputErr("%s", err.Error())
		}
		if g.All {
			g.Scope = nil
		}
		if g.Policy == "" {
			g.Policy = store.PolicyOpen
		}
		if _, ok := connector.LookupPolicy(g.Policy); !ok && !same(g, func(old store.SourceGrant) bool { return old.Policy == g.Policy }) {
			return nil, inputErr("The policy of %s is one of %s.", key, strings.Join(connector.PolicyNames(), ", "))
		}
		if g.Note = strings.TrimSpace(g.Note); utf8.RuneCountInString(g.Note) > maxNote {
			return nil, inputErr("The note on %s is at most %d characters.", key, maxNote)
		}
		switch g.Visibility {
		case "":
			g.Visibility = store.GrantVisibilityAny
		case store.GrantVisibilityAny, store.GrantVisibilityRestricted:
		default:
			return nil, inputErr("Who may use %s's grant is any drop or restricted drops.", key)
		}
		if kept != nil && !sameButNote(g, *kept) {
			return nil, inputErr("%s is a kind of grant this server does not offer: keep it as it is, or delete it.", key)
		}
		out = append(out, g)
	}
	return out, nil
}

// sameButNote is whether two grants differ in their note at most, scope entries in any order.
func sameButNote(a, b store.SourceGrant) bool {
	a.Note, b.Note = "", ""
	key := func(e store.ScopeEntry) string { return fmt.Sprintf("%#v", e) }
	order := func(s []store.ScopeEntry) []store.ScopeEntry {
		if len(s) == 0 {
			return nil
		}
		s = slices.Clone(s)
		slices.SortFunc(s, func(x, y store.ScopeEntry) int { return strings.Compare(key(x), key(y)) })
		return s
	}
	a.Scope, b.Scope = order(a.Scope), order(b.Scope)
	return reflect.DeepEqual(a, b)
}

// settleIDs gives a saved list its grant ids, in place. A grant listed with an id must be one of the
// source's, once; one listed without keeps the id of the source's grant for the same grantee
// when no other entry claims it, so a client that sends no ids edits grants rather than replacing
// them; any other is new and gets an id of its own.
func settleIDs(before, after []store.SourceGrant) error {
	claimed := map[string]bool{}
	for _, g := range after {
		if g.ID == "" {
			continue
		}
		if claimed[g.ID] || !slices.ContainsFunc(before, func(o store.SourceGrant) bool { return o.ID == g.ID }) {
			return inputErr("A grant in the list is not one of this source's; reload the grants and save again.")
		}
		claimed[g.ID] = true
	}
	for i := range after {
		if after[i].ID != "" {
			continue
		}
		if j := slices.IndexFunc(before, func(o store.SourceGrant) bool {
			return !claimed[o.ID] && o.Kind == after[i].Kind && o.Value == after[i].Value
		}); j >= 0 {
			after[i].ID = before[j].ID
		} else {
			after[i].ID = ulid.Make().String()
		}
		claimed[after[i].ID] = true
	}
	return nil
}

func sameGrants(a, b []store.SourceGrant) bool {
	key := func(gs []store.SourceGrant) string {
		out := make([]string, len(gs))
		for i, g := range gs {
			entries := make([]string, len(g.Scope))
			for j, e := range g.Scope {
				entries[j] = fmt.Sprintf("%#v", e)
			}
			sort.Strings(entries)
			out[i] = fmt.Sprintf("%s\x02%s\x02%s\x02%v\x02%s\x02%s\x02%s\x02%s", g.ID, g.Kind, g.Value, g.All, strings.Join(entries, "\x01"), g.Policy, g.Visibility, g.Note)
		}
		sort.Strings(out)
		return strings.Join(out, "\x03")
	}
	return key(a) == key(b)
}

// connectionKey is everything of a source but its grants: what reopens its pool and drops its
// cached answers when it changes.
func connectionKey(s *store.ConnectorSource) string {
	b, _ := json.Marshal([]any{s.Name, s.Driver, string(s.Config), s.SecretSealed, s.SecretRef,
		s.CacheDefault, s.CacheMin, s.Timeout, s.MaxRows, s.MaxConcurrent, s.MaxBytes})
	return string(b)
}

// CreateSource connects a source.
func (s *Service) CreateSource(ctx context.Context, a Actor, in SourceInput) (*store.ConnectorSource, error) {
	if err := s.needConnectors(); err != nil {
		return nil, err
	}
	now := s.Now()
	// CreatedBy is empty for an operator, who is no user.
	src := &store.ConnectorSource{ID: ulid.Make().String(), CreatedBy: a.UserID, CreatedAt: now, UpdatedAt: now}
	if err := s.checkMCPInput(ctx, a, nil, in); err != nil {
		return nil, err
	}
	if err := s.apply(src, in, true); err != nil {
		return nil, err
	}
	if err := settleIDs(nil, src.Grants); err != nil {
		return nil, err
	}
	if err := s.Store.Tx(ctx, func(tx store.Store) error { return tx.Connectors().CreateSource(ctx, src) }); err != nil {
		return nil, err
	}
	s.event(a, "connector.source.create", "source", src.Name, sourceDetails(src))
	return src, nil
}

// UpdateSource changes a source. Changed grants are stored at the version in.GrantsVersion names
// and re-check the source's queries before it answers, with the Impact; a change to anything else
// reopens the source and drops its answers. A grant switched to a policy that does not hold approves what waits under it
// alone, and a grant made restricted is refused while public drops' live versions run under it
// (grants addendum 10). Impact is nil when the grants did not change.
func (s *Service) UpdateSource(ctx context.Context, a Actor, id string, in SourceInput) (*store.ConnectorSource, *Impact, error) {
	if err := s.needConnectors(); err != nil {
		return nil, nil, err
	}
	stored, err := managedSource(ctx, s.Store.Connectors(), id)
	if err != nil {
		return nil, nil, err
	}
	// Read outside the transaction: checking added tools asks the server what they are.
	if err := s.checkMCPInput(ctx, a, stored, in); err != nil {
		return nil, nil, err
	}
	var src *store.ConnectorSource
	var grantsChanged, connChanged, moved bool
	var dropped int
	err = s.Store.Tx(ctx, func(tx store.Store) error {
		// Locked: a member finishing a sign-in holds the same row while it stores their token.
		cur, err := tx.Connectors().LockSource(ctx, id)
		if err != nil {
			return err
		}
		before, oldGrants := connectionKey(cur), cur.Grants
		// The row as this transaction read it, not as it was when the request began: two saves at
		// once must each be held against what they really replace.
		was := *cur
		was.Config = append([]byte(nil), cur.Config...)
		prev := cur.UpdatedAt
		if err := s.apply(cur, in, false); err != nil {
			return err
		}
		if in.Grants != nil {
			if err := settleIDs(oldGrants, cur.Grants); err != nil {
				return err
			}
		}
		if in.Grants != nil && !sameGrants(oldGrants, cur.Grants) {
			v, err := tx.Connectors().SetGrants(ctx, cur.ID, cur.Grants, in.GrantsVersion)
			if errors.Is(err, store.ErrConflict) {
				return ErrGrantsChanged
			}
			if err != nil {
				return err
			}
			// After the save, so a grant given to someone else and made restricted-only in one save counts.
			slugs, err := publicReaders(ctx, tx, cur.ID, func(q store.DropQuery) bool {
				return len(connector.RestrictedBound(q.BoundTo, cur.Grants)) > 0
			})
			if err != nil {
				return err
			}
			if len(slugs) > 0 {
				return &PublicDropsError{Slugs: slugs}
			}
			cur.GrantsVersion, grantsChanged = v, true
			if err := approveWaiting(ctx, tx, cur, s.Now()); err != nil {
				return err
			}
		}
		if connectionKey(cur) == before {
			src = cur
			return nil
		}
		connChanged = true
		// updated_at only moves forward: pools reopen and catalogs go stale on it, so two changes
		// in one millisecond must still be two values.
		cur.UpdatedAt = s.Now().UTC().Truncate(time.Millisecond)
		if !cur.UpdatedAt.After(prev) {
			cur.UpdatedAt = prev.Add(time.Millisecond)
		}
		if err := tx.Connectors().UpdateSource(ctx, cur); err != nil {
			return err
		}
		// Pointed at another server: a token a member was given for the old one must never be
		// sent to the new one, so every connection goes with the change that makes it wrong.
		if movedServer(&was, cur) {
			if dropped, err = tx.Connectors().DeleteConnections(ctx, cur.ID); err != nil {
				return err
			}
			// A member's confirmations were for the server the source named then, not for this one.
			if err := tx.Connectors().DeleteSourceConsents(ctx, cur.ID); err != nil {
				return err
			}
			moved = true
		}
		src = cur
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	s.event(a, "connector.source.update", "source", src.Name, sourceDetails(src))
	if moved {
		s.forgetSourceTools(src.ID)
		s.event(a, "connector.connections.drop", "source", src.Name, map[string]any{"connections": dropped})
	}
	if connChanged {
		s.invalidate(ctx, connector.Invalidation{SourceID: src.ID})
	}
	if !connector.TakesGrants(src) {
		// The tools it allows may have changed, and with them what its calls may do.
		if connChanged && isMCP(src) {
			s.recheckNow(ctx, a, src.ID)
		}
		return src, nil, nil
	}
	if !grantsChanged {
		return src, nil, nil
	}
	// The re-check outlives the request: grants that stand must be enforced whether or not the
	// admin's browser waits for the answer.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recheckTimeout)
	defer cancel()
	impact, err := s.recheck(rctx, a, src.ID, "", nil)
	if err != nil && impact.Err == "" {
		impact.Err = err.Error()
	}
	return src, &impact, nil
}

// publicReaders is the slugs of the public drops whose live version has a query on the source that
// match reports.
func publicReaders(ctx context.Context, tx store.Store, sourceID string, match func(store.DropQuery) bool) ([]string, error) {
	qs, err := tx.Connectors().QueriesForSource(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var slugs []string
	for _, q := range qs {
		if seen[q.DropID] {
			continue
		}
		seen[q.DropID] = true
		d, err := tx.Drops().Get(ctx, q.DropID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if d.Visibility != store.VisibilityPublic || d.CurrentDeployID == nil {
			continue
		}
		live, err := tx.Connectors().DeployQueries(ctx, *d.CurrentDeployID)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(live, func(l store.DropQuery) bool { return l.SourceID == sourceID && match(l) }) {
			slugs = append(slugs, d.Slug)
		}
	}
	sort.Strings(slugs)
	return slugs, nil
}

// approveWaiting is the open policy applied to what grants that hold left waiting: a query waits
// until every grant it runs under is open (grants addendum 10). It reads every approval, so an
// upload still in flight, which no version serves yet, is approved too.
func approveWaiting(ctx context.Context, tx store.Store, src *store.ConnectorSource, now time.Time) error {
	qs, err := tx.Connectors().QueriesForSource(ctx, src.ID)
	if err != nil {
		return err
	}
	for _, q := range qs {
		if q.State != store.QueryPending || len(q.BoundTo) == 0 ||
			!connector.BoundGrantsExist(q.BoundTo, src.Grants) || connector.Holds(q.BoundTo, src.Grants) {
			continue
		}
		a := &store.QueryApproval{DropID: q.DropID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryApproved, DecidedAt: now}
		if _, err := tx.Connectors().SetApprovalIf(ctx, a, store.QueryPending); err != nil {
			return err
		}
	}
	return nil
}

// ErrGrantsChanged is a grant change made over another admin's: the grants moved since they were
// read. It is a store.ErrConflict.
// ErrNoCatalog is a source that has no tables to list: one whose members each sign in. Its tools
// are read with the caller's own connection (SourceTools).
var ErrNoCatalog = errors.New("admin: this source has tools, read with your own connection, not tables")

// ErrBuiltIn is a change, a test or a deletion of the built-in source, which the instance makes
// and nobody sets up.
var ErrBuiltIn = fmt.Errorf("%w: the source is built in", store.ErrConflict)

// ManagedSource is the source an admin set up, by id. The one the instance makes is ErrBuiltIn:
// every path that changes, tests, deletes or reads the tables of a source starts here, so none of
// them reaches it.
func ManagedSource(ctx context.Context, repo store.ConnectorRepo, id string) (*store.ConnectorSource, error) {
	return managedSource(ctx, repo, id)
}

func managedSource(ctx context.Context, repo store.ConnectorRepo, id string) (*store.ConnectorSource, error) {
	src, err := repo.GetSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if connector.BuiltIn(src) {
		return nil, ErrBuiltIn
	}
	return src, nil
}

var ErrGrantsChanged = fmt.Errorf("%w: the source's grants changed since they were read", store.ErrConflict)

// Impact is what a re-check did, or a dry run would do: queries blocked, restored and blocked as not
// checked, in how many drops, and when the catalog it used was read if it was an old one. Err is a
// re-check that could not run, after a change that stands.
type Impact struct {
	Blocked, Restored, Unchecked int
	Drops                        int
	Stale                        *time.Time
	Err                          string
}

// GrantsImpact is a dry run of a grant change: what saving grants would block and restore, written
// nowhere.
func (s *Service) GrantsImpact(ctx context.Context, id string, grants []store.SourceGrant) (Impact, error) {
	if err := s.needConnectors(); err != nil {
		return Impact{}, err
	}
	cur, err := managedSource(ctx, s.Store.Connectors(), id)
	if err != nil {
		return Impact{}, err
	}
	kind, err := connector.KindOf(cur)
	if err != nil {
		return Impact{}, inputErr("A source of this kind takes no grants.")
	}
	if isMCP(cur) {
		return Impact{}, inputErr("An MCP source takes no grants: the server decides what each member may see.")
	}
	g, err := validGrants(kind, grants, cur.Grants)
	if err != nil {
		return Impact{}, err
	}
	if err := settleIDs(cur.Grants, g); err != nil {
		return Impact{}, err
	}
	return s.recheck(ctx, Actor{}, id, "", g)
}

// Recheck re-checks a source's queries by hand: an admin's Check again, after a re-check that used an
// old catalog or none.
func (s *Service) Recheck(ctx context.Context, a Actor, id string) (Impact, error) {
	if err := s.needConnectors(); err != nil {
		return Impact{}, err
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recheckTimeout)
	defer cancel()
	return s.recheck(rctx, a, id, "", nil)
}

// recheckTimeout bounds a re-check, catalog read included, now that it no longer ends with the
// request that started it.
const recheckTimeout = 2 * time.Minute

// retryLater re-checks a source in the background after one left queries it could not check, or
// writes that failed: after RetryDelay, then twice and four times that, three tries at most until a
// re-check leaves no doubt.
func (s *Service) retryLater(sourceID string) {
	r := s.rechecks()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.timers[sourceID] != nil || r.retries[sourceID] >= 3 {
		return
	}
	if r.timers == nil {
		r.timers, r.retries = map[string]*time.Timer{}, map[string]int{}
	}
	base := s.RetryDelay
	if base <= 0 {
		base = time.Minute
	}
	delay := base << r.retries[sourceID]
	r.retries[sourceID]++
	r.timers[sourceID] = time.AfterFunc(delay, func() {
		r.mu.Lock()
		delete(r.timers, sourceID)
		if r.closed {
			r.mu.Unlock()
			return
		}
		r.wg.Add(1)
		r.mu.Unlock()
		defer r.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), recheckTimeout)
		defer cancel()
		if _, err := s.recheck(ctx, Actor{Kind: obs.ActorSystem, Source: obs.SourceReaper}, sourceID, "", nil); err != nil {
			s.log().Error("a background re-check failed", "source", sourceID, "error", err)
		}
	})
}

// settled forgets a source's retries once a re-check leaves no doubt.
func (s *Service) settled(sourceID string) {
	r := s.rechecks()
	r.mu.Lock()
	delete(r.retries, sourceID)
	r.mu.Unlock()
}

// A ServingHook is told, in the background, after a version of a drop starts or stops serving: a
// deploy going live, a publish, a purge. Hooks run only while connectors are on, one after another
// in the order they were registered, and each logs its own failures. The built-in one, registered
// first, re-checks the drop's queries (grants addendum 5).
type ServingHook func(ctx context.Context, s *Service, dropID string)

// servingHooks is filled from init and only read after, so it takes no lock.
var servingHooks []ServingHook

// RegisterServingHook adds a hook, run after the ones registered before it. It is called from init.
func RegisterServingHook(h ServingHook) { servingHooks = append(servingHooks, h) }

func init() {
	RegisterServingHook(func(ctx context.Context, s *Service, dropID string) { s.recheckDrop(ctx, dropID) })
}

// ServingChanged runs the serving hooks for one drop in the background.
func (s *Service) ServingChanged(dropID string) {
	if s.Connectors == nil {
		return
	}
	s.rechecks().wg.Add(1)
	go func() {
		defer s.rechecks().wg.Done()
		ctx := context.Background()
		for _, h := range servingHooks {
			h(ctx, s, dropID)
		}
	}()
}

// recheckDrop re-checks one drop's queries, source by source.
func (s *Service) recheckDrop(ctx context.Context, dropID string) {
	qs, err := s.Store.Connectors().ServedByDrop(ctx, dropID)
	if err != nil {
		s.log().Error("a drop's queries could not be re-checked", "drop", dropID, "error", err)
		return
	}
	seen := map[string]bool{}
	a := Actor{Kind: obs.ActorSystem, Source: obs.SourceReaper}
	for _, q := range qs {
		if seen[q.SourceID] {
			continue
		}
		seen[q.SourceID] = true
		if _, err := s.recheck(ctx, a, q.SourceID, dropID, nil); err != nil {
			s.log().Error("a drop's queries could not be re-checked", "drop", dropID, "source", q.SourceID, "error", err)
		}
	}
}

// recheck decides every query the source serves (one drop's, when dropID is set) from what it was
// bound to, what it reads and names, and the grants now, or proposed in a dry run (grants addendum
// 5). It reads the queries' states inside the source's lock, so two re-checks never decide from one
// another's past, and closes on doubt without a catalog.
func (s *Service) recheck(ctx context.Context, a Actor, sourceID, dropID string, proposed []store.SourceGrant) (Impact, error) {
	l := s.sourceLock(sourceID)
	l.Lock()
	defer l.Unlock()
	var impact Impact
	src, err := s.Store.Connectors().GetSource(ctx, sourceID)
	if err != nil {
		return impact, err
	}
	var qs []store.ServedQuery
	if dropID != "" {
		all, err := s.Store.Connectors().ServedByDrop(ctx, dropID)
		if err != nil {
			return impact, err
		}
		for _, q := range all {
			if q.SourceID == sourceID {
				qs = append(qs, q)
			}
		}
	} else if qs, err = s.Store.Connectors().ServedQueries(ctx, sourceID); err != nil {
		return impact, err
	}
	if len(qs) == 0 {
		return impact, nil
	}
	if connector.BuiltIn(src) {
		// Nothing decides a read of the drop's own documents but who may open the drop.
		return impact, nil
	}
	granted, takes := connector.GrantedOf(src)
	if !takes {
		if isMCP(src) {
			// A source whose members each sign in is decided from their connections, not from grants.
			return s.recheckMembers(ctx, a, src, qs)
		}
		// A kind this build does not have, or one with nothing to decide: its queries are left as
		// they are.
		return impact, nil
	}
	grants := src.Grants
	dry := proposed != nil
	if dry {
		grants = proposed
	}
	checked := granted.Recheck(ctx, s.Connectors, src, grants, qs)
	impact.Stale = checked.Stale
	verdicts := checked.Verdicts
	if s.testBeforeWrite != nil && !dry {
		s.testBeforeWrite()
	}
	drops := map[string]bool{}
	blockedIn := map[string]store.ServedQuery{}
	now := s.Now()
	failed, doubt := 0, false
	for _, v := range verdicts {
		doubt = doubt || v.Unchecked
		switch {
		case !v.OK && v.Query.State != store.QueryBlocked:
			if !dry {
				wrote, err := s.block(ctx, a, src, v.Query, v.Reason, now)
				if err != nil {
					failed++
				}
				if !wrote {
					continue
				}
			}
			if v.Unchecked {
				impact.Unchecked++
			} else {
				impact.Blocked++
			}
			drops[v.Query.DropID] = true
			if _, ok := blockedIn[v.Query.DropID]; !ok {
				blockedIn[v.Query.DropID] = v.Query
			}
		case !v.OK && !v.Unchecked && strings.HasPrefix(v.Query.Reason, connector.UncheckedPrefix):
			// Blocked before as not checked, decided now: it stays blocked, for its real reason.
			if !dry {
				if err := s.reblock(ctx, src, v.Query, v.Reason, now); err != nil {
					failed++
					continue
				}
			}
			impact.Blocked++
			drops[v.Query.DropID] = true
		case v.OK && v.Query.State == store.QueryBlocked:
			if !dry {
				wrote, err := s.restore(ctx, a, src, v.Query, now)
				if err != nil {
					failed++
				}
				if !wrote {
					continue
				}
			}
			impact.Restored++
			drops[v.Query.DropID] = true
		}
	}
	impact.Drops = len(drops)
	if dry {
		return impact, nil
	}
	for dropID, q := range blockedIn {
		s.notifyBlocked(ctx, a, src, dropID, q, now)
	}
	if failed > 0 {
		impact.Err = fmt.Sprintf("%d queries could not be updated", failed)
	}
	if failed > 0 || doubt {
		s.retryLater(sourceID)
	} else {
		s.settled(sourceID)
	}
	return impact, nil
}

// block marks a query blocked, keeping its state to give back. The write is conditional on the state
// the re-check read; when a decision landed in between, it reads the state afresh and tries again,
// so an approval made mid-check is blocked too. It reports whether it blocked.
// errStaleGrants is a re-check's write refused because the source's grants moved since it read them.
var errStaleGrants = errors.New("admin: the source's grants changed since this re-check read them")

// setIfCurrent is SetApprovalIf while the source's grants are still those the re-check decided from.
// It holds the version FOR SHARE in the write's own transaction, so a grant change on any replica
// waits for it or lands first; a re-check that read older grants then writes nothing, and the newer
// change's own re-check decides. The per-source lock serialises re-checks on one replica only.
func (s *Service) setIfCurrent(ctx context.Context, src *store.ConnectorSource, ap *store.QueryApproval, want string) (bool, error) {
	var wrote bool
	err := s.Store.Tx(ctx, func(tx store.Store) error {
		v, err := tx.Connectors().GrantsVersion(ctx, src.ID)
		if err != nil {
			return err
		}
		if v != src.GrantsVersion {
			return errStaleGrants
		}
		wrote, err = tx.Connectors().SetApprovalIf(ctx, ap, want)
		return err
	})
	return wrote, err
}

func (s *Service) block(ctx context.Context, a Actor, src *store.ConnectorSource, q store.ServedQuery, reason string, now time.Time) (bool, error) {
	log := s.log().With("source", src.ID)
	seen := q.State
	for range 3 {
		if seen == store.QueryDenied || seen == store.QueryBlocked {
			return false, nil
		}
		ap := &store.QueryApproval{DropID: q.DropID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryBlocked, PriorState: seen, Reason: reason, DecidedAt: now}
		wrote, err := s.setIfCurrent(ctx, src, ap, seen)
		if errors.Is(err, errStaleGrants) {
			return false, nil
		}
		if err != nil {
			log.Error("a re-check could not block a query", "drop", q.DropSlug, "error", err)
			return false, err
		}
		if wrote {
			s.event(a, "query.block", "drop", q.DropSlug, map[string]any{"source": src.Name, "query": q.Name, "runsUnder": refsKinds(q.BoundTo)})
			s.invalidate(ctx, connector.Invalidation{SourceID: src.ID, SQLHash: q.SQLHash})
			return true, nil
		}
		fresh, err := s.Store.Connectors().GetApproval(ctx, q.DropID, src.ID, q.SQLHash)
		if err != nil {
			log.Error("a re-check could not read a query's state", "drop", q.DropSlug, "error", err)
			return false, err
		}
		seen = fresh.State
	}
	log.Error("a re-check gave up blocking a query whose state kept changing", "drop", q.DropSlug)
	return false, errors.New("admin: the query's state kept changing")
}

// reblock gives a query blocked as not checked the reason it is blocked for now.
func (s *Service) reblock(ctx context.Context, src *store.ConnectorSource, q store.ServedQuery, reason string, now time.Time) error {
	ap := &store.QueryApproval{DropID: q.DropID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryBlocked, PriorState: q.PriorState, Reason: reason, DecidedAt: now}
	_, err := s.setIfCurrent(ctx, src, ap, store.QueryBlocked)
	if errors.Is(err, errStaleGrants) {
		return nil
	}
	return err
}

// refsKinds is what a query runs under for an event line: a kind that names no person by name, a person by
// kind only, so no email reaches the log.
func refsKinds(refs []store.GrantRef) string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Kind
		if r.Value != "" && r.Kind != store.GrantEmail {
			out[i] += ":" + r.Value
		}
	}
	return strings.Join(out, " + ")
}

// restore gives a blocked query back the state it had.
func (s *Service) restore(ctx context.Context, a Actor, src *store.ConnectorSource, q store.ServedQuery, now time.Time) (bool, error) {
	back := q.PriorState
	if back == "" {
		back = store.QueryPending
	}
	// A block lifts into the open rule: a query that waited under grants now all open is approved.
	if back == store.QueryPending && len(q.BoundTo) > 0 && connector.BoundGrantsExist(q.BoundTo, src.Grants) && !connector.Holds(q.BoundTo, src.Grants) {
		back = store.QueryApproved
	}
	ap := &store.QueryApproval{DropID: q.DropID, SourceID: src.ID, SQLHash: q.SQLHash, State: back, DecidedAt: now}
	wrote, err := s.setIfCurrent(ctx, src, ap, store.QueryBlocked)
	if errors.Is(err, errStaleGrants) {
		return false, nil
	}
	if err != nil {
		s.log().Error("a re-check could not unblock a query", "drop", q.DropSlug, "error", err)
		return false, err
	}
	if wrote {
		s.event(a, "query.unblock", "drop", q.DropSlug, map[string]any{"source": src.Name, "query": q.Name, "state": back})
	}
	return wrote, nil
}

// notifyBlocked tells a drop's owner and editors, once per re-check, that a query of theirs stopped.
func (s *Service) notifyBlocked(ctx context.Context, a Actor, src *store.ConnectorSource, dropID string, q store.ServedQuery, now time.Time) {
	drop, err := s.Store.Drops().Get(ctx, dropID)
	if err != nil {
		return
	}
	people, err := dropManagers(ctx, s.Store, drop)
	if err != nil {
		s.log().Error("a blocked query's managers could not be read", "drop", drop.Slug, "error", err)
		return
	}
	actor := a.UserID
	if actor == "" {
		actor = drop.OwnerID
	}
	for _, u := range people {
		n := &store.Notification{ID: ulid.Make().String(), UserID: u, Kind: store.NotifyQueryBlocked, DropID: drop.ID, ActorID: actor,
			QuerySourceID: src.ID, QueryHash: q.SQLHash, QueryName: q.Name, Excerpt: src.Name, CreatedAt: now}
		if err := s.Store.Notifications().Notify(ctx, n, 0); err != nil {
			s.log().Error("a blocked query could not be notified", "drop", drop.Slug, "error", err)
		}
	}
}

// dropManagers is a drop's owner and its editors.
func dropManagers(ctx context.Context, st store.Store, drop *store.Drop) ([]string, error) {
	people := []string{drop.OwnerID}
	grants, err := st.Grants().ListByDrop(ctx, drop.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if g.Role == store.RoleEditor && g.UserID != nil && *g.UserID != drop.OwnerID {
			people = append(people, *g.UserID)
		}
	}
	return people, nil
}

// DeleteSource deletes a source no kept version names. An *store.InUseError names the drops.
func (s *Service) DeleteSource(ctx context.Context, a Actor, id string) error {
	if err := s.needConnectors(); err != nil {
		return err
	}
	var name string
	err := s.Store.Tx(ctx, func(tx store.Store) error {
		src, err := managedSource(ctx, tx.Connectors(), id)
		if err != nil {
			return err
		}
		name = src.Name
		return tx.Connectors().DeleteSource(ctx, id)
	})
	if err != nil {
		return err
	}
	s.event(a, "connector.source.delete", "source", name, nil)
	s.invalidate(ctx, connector.Invalidation{SourceID: id})
	return nil
}

// SourceUsage is a source's footprint on the admin's list, with how many served queries run under
// each of its grants, by grant id, and under the role (GrantRole); a query run under two grants
// counts for both.
type SourceUsage struct {
	store.SourceUsage
	GrantQueries map[string]int
}

// SourceUsage is the usage of srcs, keyed by source id, with the errors of today (UTC).
func (s *Service) SourceUsage(ctx context.Context, srcs []store.ConnectorSource) (map[string]SourceUsage, error) {
	if err := s.needConnectors(); err != nil {
		return nil, err
	}
	base, err := s.Store.Connectors().SourceUsage(ctx, s.Now())
	if err != nil {
		return nil, err
	}
	out := make(map[string]SourceUsage, len(srcs))
	for _, src := range srcs {
		qs, err := s.Store.Connectors().ServedQueries(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		u := SourceUsage{SourceUsage: base[src.ID], GrantQueries: map[string]int{}}
		for _, q := range qs {
			for _, g := range src.Grants {
				if slices.ContainsFunc(q.BoundTo, func(b store.GrantRef) bool { return b.Names(g) }) {
					u.GrantQueries[g.ID]++
				}
			}
			if slices.ContainsFunc(q.BoundTo, func(b store.GrantRef) bool { return b.Kind == store.GrantRole }) {
				u.GrantQueries[store.GrantRole]++
			}
		}
		out[src.ID] = u
	}
	return out, nil
}

// TestSource is Test connection (section 6.5): it signs in, reads the catalog afresh and counts what
// the role can read against what the scope admits. A source that does not answer is a result, not
// an error.
func (s *Service) TestSource(ctx context.Context, id string) (TestResult, error) {
	if err := s.needConnectors(); err != nil {
		return TestResult{}, err
	}
	src, err := managedSource(ctx, s.Store.Connectors(), id)
	if err != nil {
		return TestResult{}, err
	}
	if res, ok, err := s.testByAsking(ctx, src); ok {
		return res, err
	}
	if src.Kind != kindSQL {
		return TestResult{}, ErrNoCatalog
	}
	s.Connectors.ForgetCatalog(id)
	err = s.Connectors.With(ctx, src, func(open connector.Source) error { return open.Ping(ctx) })
	if err != nil {
		return TestResult{Error: sourceWords(err)}, nil
	}
	cat, err := s.Connectors.Catalog(ctx, src)
	if err != nil {
		return TestResult{Error: sourceWords(err)}, nil
	}
	return testResult(cat, src.Grants), nil
}

// TestTyped is Test connection on typed fields before they are saved: in over the stored source id
// names, so an edit is tried with the stored credential, or over nothing when id is empty. Nothing
// is stored, pooled or cached.
func (s *Service) TestTyped(ctx context.Context, id string, in SourceInput) (TestResult, error) {
	if err := s.needConnectors(); err != nil {
		return TestResult{}, err
	}
	src := &store.ConnectorSource{}
	if id != "" {
		cur, err := managedSource(ctx, s.Store.Connectors(), id)
		if err != nil {
			return TestResult{}, err
		}
		src = cur
		if in.Name == "" {
			in.Name = cur.Name
		}
	}
	if in.Name == "" {
		in.Name = "untitled" // a new source may be tried before it is named
	}
	if err := s.apply(src, in, id == ""); err != nil {
		return TestResult{}, err
	}
	if res, ok, err := s.testByAsking(ctx, src); ok {
		return res, err
	}
	if src.Kind != kindSQL {
		return TestResult{}, ErrNoCatalog
	}
	cat, err := s.Connectors.Probe(ctx, src)
	if err != nil {
		return TestResult{Error: sourceWords(err)}, nil
	}
	return testResult(cat, src.Grants), nil
}

// testByAsking tests a source of a kind that is asked rather than read. ok is false for any other
// kind. The credential is the one src carries: apply has already refused a typed address the
// stored credential was not given for.
func (s *Service) testByAsking(ctx context.Context, src *store.ConnectorSource) (res TestResult, ok bool, err error) {
	kind, kerr := connector.KindOf(src)
	if kerr != nil {
		return res, false, nil
	}
	tester, ok := kind.(connector.Tester)
	if !ok {
		return res, false, nil
	}
	var secret []byte
	if len(src.SecretSealed) > 0 {
		if secret, err = s.Connectors.Sealer().Open(src.SecretSealed); err != nil {
			// A source that cannot be asked is a result, as one that does not answer is.
			res.Error = "the stored credential cannot be opened; type it again"
			return res, true, nil
		}
	}
	status, took, terr := tester.Test(ctx, src, secret)
	res.Status, res.Took = status, took
	switch {
	case errors.Is(terr, connector.ErrTimeout):
		res.Error = "the API did not answer in time"
	case terr != nil:
		res.Error = sourceWords(terr)
	case (status == http.StatusUnauthorized || status == http.StatusForbidden) && len(secret) == 0:
		res.Error = "the API asked for a credential, and this source sends none"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		res.Error = "the credential was refused"
	case status >= 200 && status <= 299:
		res.OK = true
	default:
		res.Error = fmt.Sprintf("the API answered %d", status)
	}
	return res, true, nil
}

// testResult counts a catalog against what the grants together admit directly: a table behind a
// view is readable only through it (grants addendum 2). The role is wider when it reads more and no
// grant is everything.
func testResult(cat connector.Catalog, grants []store.SourceGrant) TestResult {
	union := connector.ScopeOfGrants(grants)
	allowed := connector.AdmitFor(union, cat).Direct
	res := TestResult{OK: true, Relations: len(cat.Relations)}
	for _, r := range cat.Relations {
		if allowed(r.Relation) {
			res.Covered++
		}
	}
	res.RoleWider = !union.All && res.Covered < res.Relations
	return res
}

func sourceWords(err error) string {
	var se *connector.SourceError
	if errors.As(err, &se) {
		return se.Msg
	}
	// Why an API gave no answer is for the admin who tests it, who can change what caused it.
	var ue *connector.UpstreamError
	if errors.As(err, &ue) && ue.Cause != "" {
		return ue.Error() + ": " + ue.Cause
	}
	return err.Error()
}

// SourceCatalog is what the role can read, or, with a scope, only what that scope admits directly.
func (s *Service) SourceCatalog(ctx context.Context, id string, scope *connector.Scope) (connector.Catalog, error) {
	if err := s.needConnectors(); err != nil {
		return connector.Catalog{}, err
	}
	src, err := managedSource(ctx, s.Store.Connectors(), id)
	if err != nil {
		return connector.Catalog{}, err
	}
	if src.Kind != kindSQL {
		return connector.Catalog{}, ErrNoCatalog
	}
	cat, err := s.Connectors.Catalog(ctx, src)
	if err != nil || scope == nil {
		return cat, err
	}
	// Only what the scope admits directly: never the tables behind a view (grants addendum 2).
	allowed := connector.AdmitFor(*scope, cat).Direct
	out := connector.Catalog{Relations: []connector.CatalogRelation{}}
	for _, r := range cat.Relations {
		if allowed(r.Relation) {
			out.Relations = append(out.Relations, r)
		}
	}
	return out, nil
}

// Reseal seals every stored credential again with the first of connectors.secrets, the last step of
// rotating them (section 6.3).
func (s *Service) Reseal(ctx context.Context, a Actor) (int, error) {
	if err := s.needConnectors(); err != nil {
		return 0, err
	}
	srcs, err := s.Store.Connectors().ListSources(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range srcs {
		src := &srcs[i]
		// The credential alone is written, and only over the one read: an admin who replaced it
		// meanwhile sealed theirs with the current key, which is what a reseal is for.
		for range 3 {
			if src.SecretSealed == nil {
				break
			}
			plain, err := s.Connectors.Sealer().Open(src.SecretSealed)
			if err != nil {
				return n, fmt.Errorf("source %s: %w", src.Name, err)
			}
			sealed, err := s.Connectors.Sealer().Seal(plain)
			if err != nil {
				return n, err
			}
			wrote, err := s.Store.Connectors().ResealSecret(ctx, src.ID, src.SecretSealed, sealed)
			if err != nil {
				return n, err
			}
			if wrote {
				n++
				break
			}
			if src, err = s.Store.Connectors().GetSource(ctx, src.ID); errors.Is(err, store.ErrNotFound) {
				break
			} else if err != nil {
				return n, err
			}
		}
	}
	// Members' connections are sealed with the same keys, and are resealed the same way: over the
	// value read, so a member who signed in again meanwhile keeps the one that sign-in sealed.
	conns, err := s.Store.Connectors().AllConnections(ctx)
	if err != nil {
		return n, err
	}
	resealed := 0
	for _, c := range conns {
		plain, err := s.Connectors.Sealer().Open(c.SecretSealed)
		if err != nil {
			return n, fmt.Errorf("a member's connection to source %s: %w", c.SourceID, err)
		}
		sealed, err := s.Connectors.Sealer().Seal(plain)
		if err != nil {
			return n, err
		}
		wrote, err := s.Store.Connectors().ResealConnection(ctx, c.SourceID, c.UserID, c.SecretSealed, sealed)
		if err != nil {
			return n, err
		}
		if wrote {
			resealed++
		}
	}
	s.event(a, "connector.secrets.reseal", "source", "*", map[string]any{"sources": n, "connections": resealed})
	return n, nil
}

// VisibilityAllowed refuses making a drop visible to everyone while its live version runs a query
// under a grant kept to restricted and private drops (grants addendum 10).
func (s *Service) VisibilityAllowed(ctx context.Context, drop *store.Drop, visibility string) error {
	if visibility != store.VisibilityPublic || drop.CurrentDeployID == nil {
		return nil
	}
	qs, err := s.Store.Connectors().DeployQueries(ctx, *drop.CurrentDeployID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var names []string
	for _, q := range qs {
		if seen[q.SourceID] {
			continue
		}
		seen[q.SourceID] = true
		src, err := s.Store.Connectors().GetSource(ctx, q.SourceID)
		if err != nil {
			return err
		}
		kind, err := connector.KindOf(src)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(qs, func(o store.DropQuery) bool {
			return o.SourceID == q.SourceID && kind.RestrictedOnly(o, src)
		}) {
			names = append(names, src.Name)
		}
	}
	if len(names) > 0 {
		sort.Strings(names)
		return &RestrictedGrantError{Sources: names}
	}
	return nil
}

// ErrBlockedByGrants is an approval of a query a grant change blocked: only the grant it runs under
// covering it again, or a redeploy under one that does, lifts a block (grants addendum 3).
var ErrBlockedByGrants = errors.New("admin: the query is blocked by its source's grants; widen the grant it runs under or redeploy it")

// decisionTarget is what a decision acts on, read in full for its events and notifications.
func (s *Service) decide(ctx context.Context, a Actor, dropID, sourceID, hash, to, reason string) error {
	if err := s.needConnectors(); err != nil {
		return err
	}
	cur, err := s.Store.Connectors().GetApproval(ctx, dropID, sourceID, hash)
	if err != nil {
		return err
	}
	if cur.State == store.QueryBlocked && to == store.QueryApproved {
		return ErrBlockedByGrants
	}
	drop, err := s.Store.Drops().Get(ctx, dropID)
	if err != nil {
		return err
	}
	src, err := s.Store.Connectors().GetSource(ctx, sourceID)
	if err != nil {
		return err
	}
	now := s.Now()
	next := &store.QueryApproval{DropID: dropID, SourceID: sourceID, SQLHash: hash, State: to, Reason: reason, DecidedBy: a.UserID, DecidedAt: now}
	err = s.Store.Tx(ctx, func(tx store.Store) error {
		wrote, err := tx.Connectors().SetApprovalIf(ctx, next, cur.State)
		if err != nil {
			return err
		}
		if !wrote {
			return fmt.Errorf("%w: the query changed while it was being decided; look again", store.ErrConflict)
		}
		return s.notifyDecision(ctx, tx, a, drop, src, cur, to, reason, now)
	})
	if err != nil {
		return err
	}
	name := "query.approve"
	if to == store.QueryDenied {
		name = "query.deny"
		s.invalidate(ctx, connector.Invalidation{SourceID: sourceID, SQLHash: hash})
	}
	s.event(a, name, "drop", drop.Slug, map[string]any{"source": src.Name, "query": cur.FirstName, "from": cur.State})
	return nil
}

// notifyDecision tells the drop's owner and editors. Decisions are never grouped: an approval and a
// denial in a row are two things a person needs to read.
func (s *Service) notifyDecision(ctx context.Context, tx store.Store, a Actor, drop *store.Drop, src *store.ConnectorSource, cur *store.QueryApproval, to, reason string, now time.Time) error {
	people, err := dropManagers(ctx, tx, drop)
	if err != nil {
		return err
	}
	actor := a.UserID
	if actor == "" {
		actor = drop.OwnerID // an operator's decision; the line still needs someone to name
	}
	excerpt := to
	if reason != "" {
		excerpt += ": " + reason
	}
	// Cut by characters, not bytes: a cut inside one is bytes the database refuses.
	if r := []rune(excerpt); len(r) > 140 {
		excerpt = string(r[:140])
	}
	for _, u := range people {
		n := &store.Notification{ID: ulid.Make().String(), UserID: u, Kind: store.NotifyQueryDecided, DropID: drop.ID, ActorID: actor,
			QuerySourceID: src.ID, QueryHash: cur.SQLHash, QueryName: cur.FirstName, Excerpt: excerpt, CreatedAt: now}
		if err := tx.Notifications().Notify(ctx, n, 0); err != nil {
			return err
		}
	}
	return nil
}

// Approve lets a query run for viewers: from pending or denied. A blocked query is refused.
func (s *Service) Approve(ctx context.Context, a Actor, dropID, sourceID, hash string) error {
	return s.decide(ctx, a, dropID, sourceID, hash, store.QueryApproved, "")
}

// Deny stops a query everywhere, with the admin's reason, which the drop's managers and its page see.
// A blocked query denied loses what the block kept, so a widened scope never brings it back.
func (s *Service) Deny(ctx context.Context, a Actor, dropID, sourceID, hash, reason string) error {
	return s.decide(ctx, a, dropID, sourceID, hash, store.QueryDenied, strings.TrimSpace(reason))
}

// SetQueryNote sets the admins' note on a query in a drop, apart from its decision. The note is never
// logged: the event says only that it changed.
func (s *Service) SetQueryNote(ctx context.Context, a Actor, dropID, sourceID, hash, note string) error {
	if err := s.needConnectors(); err != nil {
		return err
	}
	if note = strings.TrimSpace(note); utf8.RuneCountInString(note) > maxNote {
		return inputErr("A note is at most %d characters.", maxNote)
	}
	cur, err := s.Store.Connectors().GetApproval(ctx, dropID, sourceID, hash)
	if err != nil {
		return err
	}
	drop, err := s.Store.Drops().Get(ctx, dropID)
	if err != nil {
		return err
	}
	if err := s.Store.Connectors().SetApprovalNote(ctx, dropID, sourceID, hash, note); err != nil {
		return err
	}
	s.event(a, "query.note", "drop", drop.Slug, map[string]any{"query": cur.FirstName, "cleared": note == ""})
	return nil
}

// ListApprovals is the admin's Queries list.
func (s *Service) ListApprovals(ctx context.Context, opts store.ApprovalListOptions) (store.Page[store.ApprovalRow], error) {
	if err := s.needConnectors(); err != nil {
		return store.Page[store.ApprovalRow]{}, err
	}
	if opts.Now.IsZero() {
		opts.Now = s.Now()
	}
	return s.Store.Connectors().ListApprovals(ctx, opts)
}

// MemberSource is a source a member may use, with their scope on it and the grants that name them.
type MemberSource struct {
	Source store.ConnectorSource
	Scope  connector.Scope
	Grants []store.SourceGrant
	// About is what the source says of itself, for a kind whose sources do.
	About connector.About
}

// SourcesFor is the sources p may use (section 6.2), each with p's scope on it, with groups from p's
// last sign-in.
func (s *Service) SourcesFor(ctx context.Context, p auth.Principal, groups []string) ([]MemberSource, error) {
	if err := s.needConnectors(); err != nil {
		return nil, err
	}
	all, err := s.Store.Connectors().ListSources(ctx)
	if err != nil {
		return nil, err
	}
	out := []MemberSource{}
	for _, src := range all {
		if connector.BuiltIn(&src) {
			// Not a source to write a statement or a call for: a drop reads its own documents.
			continue
		}
		if !connector.TakesGrants(&src) {
			// Every member may use a source that signs each of them in: it decides what they see.
			// A source of a kind this build does not have is nobody's to use from here.
			if isMCP(&src) {
				out = append(out, MemberSource{Source: src})
			}
			continue
		}
		who := connector.WhoOf(p, groups)
		if scope, ok := connector.ScopeFor(who, src.Grants); ok {
			out = append(out, MemberSource{Source: src, Scope: scope, Grants: connector.MatchingGrants(who, src.Grants), About: connector.AboutSource(&src)})
		}
	}
	return out, nil
}

// adHocRows caps run_query's answer (section 14.3).
const adHocRows = 100

// RunAdHoc is run_query: one statement on a source p may use, checked as a deploy checks a query,
// run at most 100 rows deep, never cached, counted under the drop "-". A source p may not use is
// store.ErrNotFound, as if it did not exist.
func (s *Service) RunAdHoc(ctx context.Context, p auth.Principal, groups []string, sourceName, sql string, values map[string]string) (*connector.Answer, error) {
	if err := s.needConnectors(); err != nil {
		return nil, err
	}
	src, err := s.Store.Connectors().GetSourceByName(ctx, sourceName)
	if err != nil {
		return nil, err
	}
	if connector.BuiltIn(src) {
		return nil, store.ErrNotFound
	}
	// Whether they may use it comes first: a source a member may not use is not there.
	if connector.TakesGrants(src) && !connector.MayUse(connector.WhoOf(p, groups), src) {
		return nil, store.ErrNotFound
	}
	if src.Kind != kindSQL {
		if isMCP(src) {
			return nil, inputErr("Source %s is an MCP server: give run_query a tool and its args, not sql.", src.Name)
		}
		return nil, inputErr("Source %s is not a database: it does not take sql.", src.Name)
	}
	checker := &connector.Checker{Store: s.Store, Runtime: s.Connectors}
	q, err := checker.CheckAdHoc(ctx, src, connector.WhoOf(p, groups), sql)
	if err != nil {
		return nil, err
	}
	d, _ := connector.LookupDriver(src.Driver)
	prepared, err := connector.PreparedFrom(&q, d.Bind())
	if err != nil {
		return nil, err
	}
	qv := url.Values{}
	for k, v := range values {
		qv.Set(k, v)
	}
	args, err := connector.ParseArgs(prepared, qv, s.Now())
	if err != nil {
		return nil, err
	}
	// The caller is the visitor: their own row's groups, as the caller read them.
	viewer := connector.Viewer{UserID: p.UserID, Email: p.Email, User: &store.User{ID: p.UserID, Email: p.Email, Groups: groups}}
	args = connector.FillViewer(prepared, args, viewer, d.Bind())
	capped := *src
	capped.MaxRows = min(src.MaxRows, adHocRows)
	return s.Connectors.Run(ctx, connector.RunRequest{Source: &capped, Query: &q, DropID: "-", Args: args, ViewerID: p.UserID, Info: connector.RunQueryInfo})
}

// RunAdHocCall is a try of a call: one request on a source p may use, checked as a publish checks
// a drop's calls, never cached, counted under the drop "-". A source p may not use is
// store.ErrNotFound, as if it did not exist. A GET needs a grant of p's that covers its path and
// does not look at the grant's policy, as a try of a statement does not. A POST carries a body
// nothing checks, so it runs only under a grant whose calls serve at once, and each one that is
// sent leaves an event line: who, from where (a is the caller as an event names them), the source,
// the method and the path, never the body.
func (s *Service) RunAdHocCall(ctx context.Context, a Actor, p auth.Principal, groups []string, sourceName string, call connector.HTTPDef, values map[string]string) (*connector.Answer, error) {
	if err := s.needConnectors(); err != nil {
		return nil, err
	}
	src, err := s.Store.Connectors().GetSourceByName(ctx, sourceName)
	if err != nil {
		return nil, err
	}
	if connector.BuiltIn(src) {
		return nil, store.ErrNotFound
	}
	kind, err := connector.KindOf(src)
	if err != nil {
		return nil, store.ErrNotFound
	}
	// Whether they may use it comes first: a source a member may not use is not there, whatever
	// kind it is.
	who := connector.WhoOf(p, groups)
	if connector.TakesGrants(src) && !connector.MayUse(who, src) {
		return nil, store.ErrNotFound
	}
	tried, ok := kind.(connector.Tried)
	if !ok {
		return nil, inputErr("Source %s does not take a call: try it with a statement or a tool.", src.Name)
	}
	if call.Method == "" {
		call.Method = connector.MethodGet
	}
	q, held, err := tried.Try(ctx, connector.CheckInput{Principal: p, Who: who, DropID: "-", Visibility: store.VisibilityRestricted, Source: src,
		Def: connector.QueryDef{Name: "run_query", Source: src.Name, HTTP: &call}})
	if err != nil {
		return nil, err
	}
	if call.Method != connector.MethodGet && held {
		return nil, inputErr("A %s to %s waits for an admin under your grant: declare the call in queries.yaml and publish it.", call.Method, call.Path)
	}
	qv := url.Values{}
	for k, v := range values {
		qv.Set(k, v)
	}
	viewer := connector.Viewer{UserID: p.UserID, Email: p.Email, User: &store.User{ID: p.UserID, Email: p.Email, Groups: groups}}
	args, err := kind.Args(&q, src, qv, viewer, s.Now())
	if err != nil {
		return nil, err
	}
	ans, err := s.Connectors.Run(ctx, connector.RunRequest{Source: src, Query: &q, DropID: "-", Args: args, ViewerID: p.UserID, Info: connector.RunQueryInfo})
	var limited *connector.RateLimitError
	if call.Method != connector.MethodGet && !errors.As(err, &limited) && !errors.Is(err, connector.ErrBusy) {
		// A line for each POST that was sent, whatever the API then said; none for one that never
		// left because the budget for tries or the source's slots were spent.
		s.event(a, "connector.call.try", "source", src.Name,
			map[string]any{"method": call.Method, "path": call.Path})
	}
	return ans, err
}
