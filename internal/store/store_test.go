package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/warning"
)

var ctx = context.Background()

func open(t testing.TB) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func meta(session, project, title string, ws ...warning.Code) protocol.HandoffMeta {
	m := protocol.HandoffMeta{
		SessionID: session, Cwd: "/Users/demo/" + project, OS: "darwin", Title: title,
		FirstPrompt: "első prompt " + title, SessionLastTS: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Git:          gitinfo.Info{IsRepo: true, ProjectKey: "github.com/demo/" + project, IsGitHub: true, Branch: "main", Commit: "abc"},
		BundleSHA256: hex.EncodeToString(make([]byte, 32)), BundleSize: 10,
	}
	for _, c := range ws {
		m.Warnings = append(m.Warnings, warning.Warning{Code: c, Message: string(c) + " message", Hint: "to do"})
	}
	return m
}

func TestMigrateIdempotent(t *testing.T) {
	s, dir := open(t)
	s.Close()
	s2, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	s2.Close()
	if _, err := os.Stat(filepath.Join(dir, "claudeoff.db")); err != nil {
		t.Fatal(err)
	}
}

func TestDevices(t *testing.T) {
	s, _ := open(t)
	d, tok, err := s.AddDevice(ctx, "mac-intel")
	if err != nil || len(tok) < 40 {
		t.Fatalf("AddDevice: %v, token len %d", err, len(tok))
	}
	if _, _, err := s.AddDevice(ctx, "mac-intel"); err == nil {
		t.Error("two active machines cannot share a name")
	}
	if _, _, err := s.AddDevice(ctx, "rossz név/../"); err == nil {
		t.Error("invalid name")
	}
	got, err := s.DeviceByToken(ctx, tok)
	if err != nil || got.ID != d.ID {
		t.Fatalf("DeviceByToken: %+v %v", got, err)
	}
	if _, err := s.DeviceByToken(ctx, tok+"x"); !errors.Is(err, ErrNotFound) {
		t.Error("rossz token")
	}
	// The raw token must never get into the database.
	var n int
	s.db.QueryRow(`SELECT count(*) FROM devices WHERE token_hash = ?`, tok).Scan(&n)
	if n != 0 {
		t.Error("the token was stored in the clear")
	}
	must(t, s.TouchDevice(ctx, d.ID, "windows", "amd64", "v0.2.0"))
	must(t, s.RevokeDevice(ctx, "mac-intel"))
	if _, err := s.DeviceByToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Error("a revoked token must not work")
	}
	if err := s.RevokeDevice(ctx, "mac-intel"); !errors.Is(err, ErrNotFound) {
		t.Error("revoking twice")
	}
	if _, _, err := s.AddDevice(ctx, "mac-intel"); err != nil {
		t.Errorf("can be added again after revoking: %v", err)
	}
	ds, _ := s.Devices(ctx)
	if len(ds) != 2 || ds[0].RevokedAt != nil || ds[1].RevokedAt == nil || ds[1].OS != "windows" {
		t.Errorf("Devices: %+v", ds)
	}
}

func TestHandoffLifecycle(t *testing.T) {
	s, _ := open(t)
	mac, _, _ := s.AddDevice(ctx, "mac")
	win, _, _ := s.AddDevice(ctx, "win")
	sess := "11111111-2222-4333-8444-555555555555"

	m1 := meta(sess, "wanderer", "Első", warning.DirtyTree, warning.DirtyTree, warning.Unpushed)
	m1.ContextTokens = 182000
	id1, sup, err := s.CreateHandoff(ctx, mac, m1)
	if err != nil || len(sup) != 0 {
		t.Fatalf("Create: %v %v", err, sup)
	}
	h, err := s.Handoff(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if h.ContextTokens != 182000 {
		t.Errorf("context tokens not stored: %d", h.ContextTokens)
	}
	if h.Status != protocol.StatusWaiting || h.Device != "mac" || h.Project.Key != "github.com/demo/wanderer" ||
		h.Project.DisplayName != "wanderer" || !h.Project.IsGitHub || len(h.Warnings) != 2 || h.Git.Branch != "main" ||
		h.SessionLastTS == nil || !h.BundleAvailable {
		t.Fatalf("Handoff: %+v", h)
	}

	must(t, s.Pickup(ctx, id1, win, `C:\Users\varad\Develop\Wanderer`))
	h, _ = s.Handoff(ctx, id1)
	if h.Status != protocol.StatusPicked || len(h.Pickups) != 1 || h.Pickups[0].Device != "win" {
		t.Fatalf("After pickup: %+v", h)
	}

	id2, sup, err := s.CreateHandoff(ctx, win, meta(sess, "wanderer", "Második"))
	if err != nil || len(sup) != 1 || sup[0] != id1 {
		t.Fatalf("superseded: %v %v", err, sup)
	}
	h, _ = s.Handoff(ctx, id1)
	if h.Status != protocol.StatusSuperseded {
		t.Errorf("old status: %s", h.Status)
	}
	// Picking up a superseded handoff does not set it back to picked.
	must(t, s.Pickup(ctx, id1, mac, "/x"))
	if h, _ = s.Handoff(ctx, id1); h.Status != protocol.StatusSuperseded {
		t.Errorf("superseded maradjon: %s", h.Status)
	}
	must(t, s.Archive(ctx, id2))
	if h, _ = s.Handoff(ctx, id2); h.Status != protocol.StatusArchived {
		t.Errorf("archive: %s", h.Status)
	}
	if err := s.Archive(ctx, "nincs"); !errors.Is(err, ErrNotFound) {
		t.Error("archive of a nonexistent handoff")
	}
	if _, err := s.Handoff(ctx, "nincs"); !errors.Is(err, ErrNotFound) {
		t.Error("nonexistent handoff")
	}
	if err := s.Pickup(ctx, "nincs", mac, "/x"); !errors.Is(err, ErrNotFound) {
		t.Error("pickup of a nonexistent handoff")
	}
}

func TestListFilters(t *testing.T) {
	s, _ := open(t)
	mac, _, _ := s.AddDevice(ctx, "mac")
	win, _, _ := s.AddDevice(ctx, "win")
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	s.now = func() time.Time { tick++; return base.Add(time.Duration(tick) * time.Minute) }

	create := func(dev protocol.Device, sess, project, title string, ws ...warning.Code) string {
		id, _, err := s.CreateHandoff(ctx, dev, meta(sess, project, title, ws...))
		must(t, err)
		return id
	}
	a := create(mac, "aaaaaaaa-2222-4333-8444-555555555555", "wanderer", "Összeadó függvény", warning.NoGitHubRemote)
	b := create(win, "bbbbbbbb-2222-4333-8444-555555555555", "amber", "Pálya szerkesztő")
	c := create(mac, "cccccccc-2222-4333-8444-555555555555", "amber", "Hangok", warning.DirtyTree)
	must(t, s.Archive(ctx, b))

	ids := func(f Filter) []string {
		t.Helper()
		l, err := s.ListHandoffs(ctx, f)
		must(t, err)
		var out []string
		for _, h := range l.Handoffs {
			out = append(out, h.ID)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	eq("all, newest first", ids(Filter{}), c, b, a)
	eq("projekt", ids(Filter{Project: "github.com/demo/amber"}), c, b)
	eq("machine", ids(Filter{Device: "mac"}), c, a)
	eq("status", ids(Filter{Status: "archived"}), b)
	eq("any warning", ids(Filter{Warning: "any"}), c, a)
	eq("a specific warning", ids(Filter{Warning: "NO_GITHUB_REMOTE"}), a)
	eq("FTS without accents", ids(Filter{Query: "fuggveny"}), a)
	eq("FTS prefix", ids(Filter{Query: "szerk"}), b)
	eq("FTS projekt", ids(Filter{Query: "wanderer"}), a)
	eq("FTS machine", ids(Filter{Query: "win"}), b)
	eq("FTS operator injection", ids(Filter{Query: `"NEAR( OR *) -`}))
	eq("combined", ids(Filter{Device: "mac", Warning: "any", Query: "hang"}), c)
	eq("since", ids(Filter{Since: base.Add(150 * time.Second)}), c)

	ps, err := s.Projects(ctx)
	must(t, err)
	if len(ps) != 2 || ps[0].Key != "github.com/demo/amber" || ps[0].HandoffCount != 2 || ps[0].LastID != c ||
		len(ps[0].LastWarnings) != 1 || ps[0].LastWarnings[0] != "DIRTY_TREE" || !ps[0].IsGitHub {
		t.Errorf("Projects: %+v", ps)
	}

	// Paging
	l, err := s.ListHandoffs(ctx, Filter{Limit: 2})
	must(t, err)
	if len(l.Handoffs) != 2 || l.NextCursor == "" {
		t.Fatalf("first page: %d, cursor %q", len(l.Handoffs), l.NextCursor)
	}
	eq("second page", ids(Filter{Limit: 2, Cursor: l.NextCursor}), a)
	if _, err := s.ListHandoffs(ctx, Filter{Cursor: "szemét"}); err == nil {
		t.Error("invalid cursor")
	}
}

func TestPreview(t *testing.T) {
	s, _ := open(t)
	dev, _, _ := s.AddDevice(ctx, "mac")
	sess := "11111111-2222-4333-8444-555555555555"
	dir := t.TempDir()
	jsonl := filepath.Join(dir, sess+".jsonl")
	os.WriteFile(jsonl, []byte(`{"type":"user","message":{"role":"user","content":"helló"}}`+"\n"), 0o600)
	var buf bytes.Buffer
	must(t, bundle.Write(&buf, session.File{ID: sess, JSONL: jsonl}, bundle.Options{}))
	sum := sha256.Sum256(buf.Bytes())
	m := meta(sess, "p", "t")
	m.BundleSHA256 = hex.EncodeToString(sum[:])
	p, err := s.Blobs.Receive(bytes.NewReader(buf.Bytes()), 1<<20, m.BundleSHA256)
	must(t, err)
	must(t, p.Commit())
	id, _, err := s.CreateHandoff(ctx, dev, m)
	must(t, err)
	msgs, err := s.Preview(ctx, id)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "helló" {
		t.Fatalf("Preview: %+v %v", msgs, err)
	}
	// The second time it comes from the database: it works without the blob too.
	f, _ := s.Blobs.Open(m.BundleSHA256)
	f.Close()
	os.Remove(filepath.Join(s.Blobs.dir, m.BundleSHA256))
	if msgs, err := s.Preview(ctx, id); err != nil || len(msgs) != 1 {
		t.Errorf("stored preview: %+v %v", msgs, err)
	}
	if _, err := s.Preview(ctx, "nincs"); !errors.Is(err, ErrNotFound) {
		t.Error("nonexistent")
	}
}

func TestBlobs(t *testing.T) {
	s, dir := open(t)
	data := []byte("bundle tartalom")
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	if _, err := s.Blobs.Receive(bytes.NewReader(data), 5, sha); !errors.Is(err, ErrTooLarge) {
		t.Errorf("size limit: %v", err)
	}
	if _, err := s.Blobs.Receive(bytes.NewReader(data), 100, hex.EncodeToString(make([]byte, 32))); !errors.Is(err, ErrChecksum) {
		t.Errorf("checksum: %v", err)
	}
	p, err := s.Blobs.Receive(bytes.NewReader(data), 100, sha)
	must(t, err)
	must(t, p.Commit())
	p2, err := s.Blobs.Receive(bytes.NewReader(data), 100, sha)
	must(t, err)
	must(t, p2.Commit()) // same content: dedup

	f, err := s.Blobs.Open(sha)
	must(t, err)
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, data) {
		t.Error("different content")
	}
	if _, err := s.Blobs.Open("../claudeoff.db"); err == nil {
		t.Error("path traversal")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "blobs"))
	if len(entries) != 1 {
		t.Errorf("temporary files were left: %d entries", len(entries))
	}
}

func TestListPerformance10k(t *testing.T) {
	if os.Getenv("CLAUDEOFF_PERF") != "1" {
		t.Skip("requires CLAUDEOFF_PERF=1 (~15 s)")
	}
	s, _ := open(t)
	dev, _, _ := s.AddDevice(ctx, "mac")
	start := time.Now()
	for i := range 10000 {
		ws := []warning.Code{}
		if i%7 == 0 {
			ws = append(ws, warning.NoGit)
		}
		_, _, err := s.CreateHandoff(ctx, dev, meta(fmt.Sprintf("%08d-2222-4333-8444-555555555555", i), fmt.Sprintf("p%d", i%40), fmt.Sprintf("cím %d függvény", i), ws...))
		must(t, err)
	}
	t.Logf("inserting 10,000 handoffs: %v", time.Since(start))
	for _, f := range []Filter{{}, {Warning: "any"}, {Query: "fuggveny"}, {Project: "github.com/demo/p7"}} {
		start = time.Now()
		_, err := s.ListHandoffs(ctx, f)
		must(t, err)
		d := time.Since(start)
		t.Logf("lista %+v: %v", f, d)
		if d > 200*time.Millisecond {
			t.Errorf("slow list (%v) with filter %+v", d, f)
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRevokeAndDeleteDevice(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	a, _, _ := s.AddDevice(ctx, "a")
	if err := s.DeleteDevice(ctx, a.ID); !errors.Is(err, ErrDeviceActive) {
		t.Fatalf("an active machine must not be deleted: %v", err)
	}
	if err := s.RevokeDeviceByID(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeDeviceByID(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: %v", err)
	}
	if err := s.DeleteDevice(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if ds, _ := s.Devices(ctx); len(ds) != 0 {
		t.Errorf("still listed: %+v", ds)
	}
}

func TestPruneBlobs(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dev, _, _ := st.AddDevice(ctx, "m1")
	put := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		sha := hex.EncodeToString(sum[:])
		p, err := st.Blobs.Receive(strings.NewReader(content), 1<<20, sha)
		if err != nil {
			t.Fatal(err)
		}
		p.Commit()
		return sha
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now.AddDate(0, 0, -100) }
	oldSHA, sharedSHA := put("old"), put("shared")
	sid := func(n string) string { return "11111111-2222-4333-8444-5555555555" + n }
	add := func(n, sha string) string {
		id, _, err := st.CreateHandoff(ctx, dev, protocol.HandoffMeta{SessionID: sid(n), Cwd: "/x", Git: gitinfo.Info{ProjectKey: "p"}, BundleSHA256: sha, BundleSize: 5})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldID, sharedOld := add("11", oldSHA), add("12", sharedSHA)
	st.now = func() time.Time { return now.AddDate(0, 0, -10) }
	sharedNew := add("13", sharedSHA)
	st.now = func() time.Time { return now }

	n, _, err := st.PruneBlobs(ctx, now.AddDate(0, 0, -90))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if st.Blobs.Exists(oldSHA) {
		t.Error("the expired bundle is still on disk")
	}
	if !st.Blobs.Exists(sharedSHA) {
		t.Error("a bundle still used by a younger handoff was deleted")
	}
	if h, _ := st.Handoff(ctx, oldID); h.BundleAvailable {
		t.Error("the expired handoff still claims a bundle")
	}
	if h, _ := st.Handoff(ctx, sharedOld); h.BundleAvailable {
		t.Error("expired handoff available")
	}
	if h, _ := st.Handoff(ctx, sharedNew); !h.BundleAvailable {
		t.Error("the young handoff lost its bundle")
	}
	if n, _, _ := st.PruneBlobs(ctx, now.AddDate(0, 0, -90)); n != 0 {
		t.Errorf("second run pruned %d", n)
	}
}

func TestPairingExpires(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	code, err := st.CreatePairing(ctx, 10*time.Minute, 2)
	if err != nil || len(code) != PairingCodeLen {
		t.Fatalf("%q %v", code, err)
	}
	if ok, _ := st.ConsumePairing(ctx, code); !ok {
		t.Fatal("first use")
	}
	st.now = func() time.Time { return now.Add(11 * time.Minute) }
	if ok, _ := st.ConsumePairing(ctx, code); ok {
		t.Error("an expired code was accepted")
	}
	if p, _ := st.PairingState(ctx); p.Active {
		t.Error("expired code reported active")
	}
}
