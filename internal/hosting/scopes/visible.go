package scopes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/lib/pq"
)

// Levels tag the read windows of one count trail. A window carries every
// level whose member set holds it, so one ClickHouse query counts them all
// over the same visible set and a part can never exceed its whole.
const (
	LevelResource uint8 = 1 << iota
	LevelEnvironment
	LevelProject
	LevelInstance
)

// MaxWindows bounds one machine-output read. A larger scope is refused as
// too large rather than silently cut. Windows are counted as the query
// reads them: one per machine stretch, whatever members it came from.
const MaxWindows = 400

// MaxCountWindows bounds one count trail, narrow and instance halves
// together. Counts send their windows as an external table, so they can
// read more than a page.
const MaxCountWindows = 4000

// MaxInstanceMembers bounds the interval half of the instance set.
const MaxInstanceMembers = 4000

// ErrTooLarge means the visible set would need more than MaxWindows windows.
var ErrTooLarge = errors.New("scope too large")

// Window is one stretch of one machine's output a caller may read: lines of
// SandboxID stamped with one of Tenants, with From <= ts <= To. Kind and
// ResourceID name the member it came from; Kind is empty for a current
// machine read at instance level outside any placement.
type MachineWindow struct {
	SandboxID  string
	Tenants    []string
	From, To   time.Time
	Levels     uint8
	Kind       string
	ResourceID string
	Uncertain  bool
}

// Visible is the caller's view of machine output for one read.
type Visible struct {
	Windows []MachineWindow
	// About is true when a member was uncertain or the member set was cut.
	About bool
	// Fence identifies what a bounded read returns: every member with its
	// clipped [From, Until] and flags, the private right and the hidden
	// machines. Open is left out: with a fixed end, an open member's Until
	// is that end, so a member closing after it leaves the fence unchanged.
	// History pages and counts compare it.
	Fence [32]byte
	// Members identifies the member set without timestamps, with Open and
	// the hidden machines. A stream, whose end moves, compares it.
	Members [32]byte
}

// hiddenMachinesSQL finds machines a caller without the private right must
// not read at all in [$2,$3]: any machine with a restricted interval in the
// window, in any tenant or table, or with a private marker on an interval's
// incarnation, and any machine whose current incarnation is private (the
// batch form of master's CanAccessMachine, sandbox.PrivateMachines). Open
// intervals count up to infinity, which can only hide more.
const hiddenMachinesSQL = `SELECT DISTINCT x.sandbox_id FROM (
 SELECT sandbox_id,incarnation,restricted,valid_from,COALESCE(valid_until,'infinity') AS until_ts
 FROM hosting_placement_intervals WHERE sandbox_id=ANY($1::text[])
 UNION ALL
 SELECT sandbox_id,incarnation,restricted,valid_from,COALESCE(valid_until,'infinity')
 FROM hosting_app_target_intervals WHERE sandbox_id=ANY($1::text[])
) x WHERE x.valid_from<=$3 AND x.until_ts>=$2 AND (x.restricted OR EXISTS (
 SELECT 1 FROM sandbox_app_private_machines p WHERE p.sandbox_id=x.sandbox_id AND p.incarnation=x.incarnation))`

// hidden returns the machines of ids a caller without the private right
// may not read in [from,to]. A failed read is an error, never an answer.
func (s *Service) hidden(ctx context.Context, ids []string, from, to time.Time) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(ids) == 0 {
		return out, nil
	}
	var found []string
	if err := s.db.SelectContext(ctx, &found, hiddenMachinesSQL, pq.Array(ids), from, to); err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	current, err := sandbox.PrivateMachines(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	for id := range current {
		out[id] = true
	}
	return out, nil
}

// Windows turns machine members into read windows for one caller. Without
// the private right, a machine is dropped whole when any of its intervals in
// the window is restricted or private; with it, nothing is dropped. levels
// tags each member (nil tags every window with all). Members without a
// machine (databases, products) carry no machine output and are skipped.
func (s *Service) Windows(ctx context.Context, tenant string, members []Member, from, to time.Time,
	private bool, levels func(Member) uint8) (Visible, error) {
	return s.WindowsUpTo(ctx, tenant, members, from, to, private, levels, MaxWindows)
}

// WindowsUpTo is Windows with its own bound on the query windows.
func (s *Service) WindowsUpTo(ctx context.Context, tenant string, members []Member, from, to time.Time,
	private bool, levels func(Member) uint8, limit int) (Visible, error) {
	var v Visible
	if s == nil || s.db == nil || tenant == "" {
		return v, ErrNotFound
	}
	var ids []string
	for _, m := range members {
		if m.SandboxID != "" && !slices.Contains(ids, m.SandboxID) {
			ids = append(ids, m.SandboxID)
		}
	}
	hide := map[string]bool{}
	if !private {
		var err error
		if hide, err = s.hidden(ctx, ids, from, to); err != nil {
			return v, err
		}
	}
	for _, m := range members {
		if m.SandboxID == "" || hide[m.SandboxID] || m.Restricted && !private || !m.Until.After(m.From) {
			continue
		}
		tenants := []string{tenant}
		if m.MachineTenant != "" && m.MachineTenant != tenant {
			tenants = append(tenants, m.MachineTenant)
		}
		lv := LevelResource | LevelEnvironment | LevelProject | LevelInstance
		if levels != nil {
			lv = levels(m)
		}
		if lv == 0 {
			continue
		}
		v.About = v.About || m.Uncertain
		v.Windows = append(v.Windows, MachineWindow{SandboxID: m.SandboxID, Tenants: tenants, From: m.From, To: m.Until,
			Levels: lv, Kind: m.Kind, ResourceID: m.ResourceID, Uncertain: m.Uncertain})
	}
	v.Windows = mergeWindows(v.Windows, true)
	if len(QueryWindows(v.Windows)) > limit {
		return Visible{}, ErrTooLarge
	}
	v.Fence = fence(members, private, hide, true)
	v.Members = fence(members, private, hide, false)
	return v, nil
}

// QueryWindows are the windows a ClickHouse read needs: windows of the same
// machine, tenants and levels are joined whatever member they came from, so
// a machine placed in a member and also read as a current machine costs one
// window. The result carries no member and is for reading, not attribution.
func QueryWindows(ws []MachineWindow) []MachineWindow {
	out := make([]MachineWindow, 0, len(ws))
	for _, w := range ws {
		w.Kind, w.ResourceID = "", ""
		out = append(out, w)
	}
	return mergeWindows(out, false)
}

// mergeWindows joins overlapping windows of the same machine, tenants and
// levels, and of the same member when byMember is set, so a member split
// across several intervals costs one predicate.
func mergeWindows(ws []MachineWindow, byMember bool) []MachineWindow {
	key := func(w MachineWindow) string {
		k := w.SandboxID + "\x00" + strings.Join(w.Tenants, "\x01") + "\x00" + string(rune('0'+w.Levels))
		if byMember {
			k += "\x00" + w.Kind + "\x00" + w.ResourceID
		}
		return k
	}
	slices.SortFunc(ws, func(a, b MachineWindow) int {
		if c := strings.Compare(key(a), key(b)); c != 0 {
			return c
		}
		return a.From.Compare(b.From)
	})
	out := ws[:0]
	for _, w := range ws {
		if n := len(out); n > 0 && key(out[n-1]) == key(w) && !w.From.After(out[n-1].To) {
			if w.To.After(out[n-1].To) {
				out[n-1].To = w.To
			}
			out[n-1].Uncertain = out[n-1].Uncertain || w.Uncertain
			continue
		}
		out = append(out, w)
	}
	return out
}

// fence hashes identities, flags and the hidden set. bounded adds each
// member's clipped [From, Until] and leaves Open out (the Visible.Fence of a
// read with a fixed end); otherwise no timestamp is hashed, since an open
// member's Until is now and moves on every call, and Open is.
func fence(members []Member, private bool, hide map[string]bool, bounded bool) [32]byte {
	keys := make([]string, 0, len(members))
	for _, m := range members {
		parts := []string{m.Kind, m.ResourceID, m.Environment, m.SandboxID, m.MachineTenant,
			boolKey(m.Restricted), boolKey(m.Uncertain)}
		if bounded {
			parts = append(parts, m.From.UTC().Format(time.RFC3339Nano), m.Until.UTC().Format(time.RFC3339Nano))
		} else {
			parts = append(parts, boolKey(m.Open))
		}
		keys = append(keys, strings.Join(parts, "\x00"))
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	hidden := make([]string, 0, len(hide))
	for id := range hide {
		hidden = append(hidden, id)
	}
	slices.Sort(hidden)
	data, _ := json.Marshal([]any{bounded, keys, private, hidden})
	return sha256.Sum256(data)
}

func boolKey(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// InstanceMembers is the interval half of the instance Logs set: every
// machine member of every project of the tenant in the window, by the same
// reader rule as a narrow scope, so the instance set holds every narrow set.
// It needs no project and is never sent to the browser.
func (s *Service) InstanceMembers(ctx context.Context, tenant string, w Window) ([]Member, bool, error) {
	if !s.EnabledFor(tenant) {
		return nil, false, ErrNotFound
	}
	var to any
	if !w.To.IsZero() {
		to = w.To
	}
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var members []Member
	err = tx.SelectContext(ctx, &members, membersSQL, tenant, "", "", "", "", pq.Array(machineKinds),
		w.From, to, "", MaxInstanceMembers+1)
	if err != nil {
		return nil, false, err
	}
	truncated := len(members) > MaxInstanceMembers
	if truncated {
		members = members[:MaxInstanceMembers]
	}
	return members, truncated, tx.Commit()
}

// CurrentMachines are the tenant's current, non-deleted machines whose
// backend tenant is the instance itself, the machines master's per-machine
// history route serves (sandbox_log_history.go: Config.TenantID must equal
// the verified tenant). Instance Logs reads them over the whole window.
// Machines with another backend tenant are read only through intervals.
func (s *Service) CurrentMachines(ctx context.Context, tenant string, limit int) ([]string, error) {
	if !s.EnabledFor(tenant) {
		return nil, ErrNotFound
	}
	var ids []string
	err := s.db.SelectContext(ctx, &ids, `SELECT id FROM sandbox_instances
 WHERE COALESCE(NULLIF(instance_id,''),tenant_id)=$1 AND tenant_id=$1 AND destroyed_at IS NULL
 AND desired_state IS DISTINCT FROM 'terminated' AND lifecycle_state IS DISTINCT FROM 'terminated'
 ORDER BY id LIMIT $2`, tenant, limit+1)
	return ids, err
}

// InstanceVisible is the instance Logs machine set for one caller (plan
// 5.5): the tenant's current machines over the whole window, plus every
// machine member of every project through its intervals, minus hidden
// machines for a caller without the private right. Every window is tagged
// LevelInstance. It always contains every narrow scope's windows for the
// same caller and window, because both come from the same reader rule and
// the same hidden set. limit bounds the query windows (MaxWindows for a
// page); a larger set is ErrTooLarge.
func (s *Service) InstanceVisible(ctx context.Context, tenant string, from, to time.Time, private bool, limit int) (Visible, error) {
	members, truncated, err := s.InstanceMembers(ctx, tenant, Window{From: from, To: to})
	if err != nil {
		return Visible{}, err
	}
	current, err := s.CurrentMachines(ctx, tenant, limit)
	if err != nil {
		return Visible{}, err
	}
	if len(current) > limit {
		return Visible{}, ErrTooLarge
	}
	for _, id := range current {
		members = append(members, Member{SandboxID: id, MachineTenant: tenant, From: from, Until: to, Open: true})
	}
	v, err := s.WindowsUpTo(ctx, tenant, members, from, to, private, func(Member) uint8 { return LevelInstance }, limit)
	v.About = v.About || truncated
	return v, err
}
