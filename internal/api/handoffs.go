package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
)

const maxMetaBytes = 1 << 20

// createHandoff: multipart, first the `meta` (JSON) part, then the `bundle` (tar.gz) part.
// The bundle is streamed into the blob store, verified with sha256, never held in memory.
func (s *Server) createHandoff(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.opt.MaxUploadBytes+maxMetaBytes+64*1024)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "multipart/form-data kérés kell (meta + bundle)")
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "meta" {
		writeError(w, http.StatusBadRequest, "az első résznek a `meta`-nak kell lennie")
		return
	}
	var m protocol.HandoffMeta
	if err := json.NewDecoder(io.LimitReader(part, maxMetaBytes)).Decode(&m); err != nil {
		writeError(w, http.StatusBadRequest, "hibás meta JSON: "+err.Error())
		return
	}
	if err := sanitizeMeta(&m); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	part, err = mr.NextPart()
	if err != nil || part.FormName() != "bundle" {
		writeError(w, http.StatusBadRequest, "a második résznek a `bundle`-nek kell lennie")
		return
	}
	pending, err := s.store.Blobs.Receive(part, s.opt.MaxUploadBytes, m.BundleSHA256)
	if err != nil {
		var mbe *http.MaxBytesError
		switch {
		case errors.Is(err, store.ErrTooLarge), errors.As(err, &mbe):
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a csomag nagyobb a megengedettnél (%d MB)", s.opt.MaxUploadBytes>>20))
		case errors.Is(err, store.ErrChecksum):
			writeError(w, http.StatusBadRequest, "sérült feltöltés: az sha256 nem egyezik")
		default:
			s.internal(w, r, err)
		}
		return
	}
	committed := false
	defer func() {
		if !committed {
			pending.Discard()
		}
	}()
	if m.BundleSize != 0 && m.BundleSize != pending.Size {
		writeError(w, http.StatusBadRequest, "sérült feltöltés: a méret nem egyezik")
		return
	}
	m.BundleSize = pending.Size
	info, err := validateBundle(pending, m.SessionID, s.opt.MaxUnpackedSize)
	if err != nil {
		writeError(w, http.StatusBadRequest, "érvénytelen csomag: "+err.Error())
		return
	}
	m.HasHistory, m.HasPatch = info.HasHistory, info.HasPatch
	if err := pending.Commit(); err != nil {
		s.internal(w, r, err)
		return
	}
	committed = true
	id, sup, err := s.store.CreateHandoff(r.Context(), deviceFrom(r.Context()), m)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// The preview is computed in the background so the dashboard detail page loads instantly.
	go func() {
		if _, err := s.store.Preview(context.Background(), id); err != nil {
			s.log.Warn("előnézet számítása sikertelen", "id", id, "err", err)
		}
	}()
	s.log.Info("új handoff", "id", id, "session", m.SessionID, "project", m.Git.ProjectKey,
		"size", m.BundleSize, "warnings", len(m.Warnings), "superseded", len(sup))
	writeJSON(w, http.StatusCreated, protocol.CreateResponse{ID: id, Superseded: sup, Warnings: m.Warnings})
}

func validateBundle(p *store.Pending, sessionID string, max int64) (bundle.Info, error) {
	f, err := p.Open()
	if err != nil {
		return bundle.Info{}, err
	}
	defer f.Close()
	return bundle.Validate(f, sessionID, max)
}

var validStatus = map[string]bool{
	protocol.StatusWaiting: true, protocol.StatusPicked: true,
	protocol.StatusSuperseded: true, protocol.StatusArchived: true,
}

func (s *Server) listHandoffs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.Filter{
		Project: q.Get("project"), Device: q.Get("device"), Status: q.Get("status"),
		Warning: q.Get("warning"), Query: q.Get("q"), Cursor: q.Get("cursor"),
	}
	if f.Status != "" && !validStatus[f.Status] {
		writeError(w, http.StatusBadRequest, "ismeretlen status")
		return
	}
	if f.Warning != "" && f.Warning != "any" && !codeRe.MatchString(f.Warning) {
		writeError(w, http.StatusBadRequest, "ismeretlen warning kód")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "érvénytelen limit")
			return
		}
		f.Limit = n
	}
	if v := q.Get("since"); v != "" {
		t, err := parseSince(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "érvénytelen since (RFC3339 vagy ÉÉÉÉ-HH-NN)")
			return
		}
		f.Since = t
	}
	l, err := s.store.ListHandoffs(r.Context(), f)
	if err != nil {
		if errors.Is(err, store.ErrBadCursor) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func parseSince(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.ParseInLocation("2006-01-02", v, time.Local)
}

// handoffID returns the id from the path; only UUID-shaped ids pass (against path traversal and SQL too).
func handoffID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !session.ValidID(id) {
		writeError(w, http.StatusNotFound, "nincs ilyen handoff")
		return "", false
	}
	return id, true
}

func (s *Server) getHandoff(w http.ResponseWriter, r *http.Request) {
	id, ok := handoffID(w, r)
	if !ok {
		return
	}
	h, err := s.store.Handoff(r.Context(), id)
	if s.notFoundOr(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) getBundle(w http.ResponseWriter, r *http.Request) {
	id, ok := handoffID(w, r)
	if !ok {
		return
	}
	h, err := s.store.Handoff(r.Context(), id)
	if s.notFoundOr(w, r, err) {
		return
	}
	if !h.BundleAvailable {
		writeError(w, http.StatusGone, "a csomag a megőrzési idő lejárta miatt törölve")
		return
	}
	f, err := s.store.Blobs.Open(h.BundleSHA256)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusGone, "a csomag fájlja hiányzik a szerverről")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set(protocol.HeaderSHA256, h.BundleSHA256)
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+`.tar.gz"`)
	http.ServeContent(w, r, "", h.CreatedAt, f)
}

func (s *Server) pickup(w http.ResponseWriter, r *http.Request) {
	id, ok := handoffID(w, r)
	if !ok {
		return
	}
	var req protocol.PickupRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil || req.TargetCwd == "" {
		writeError(w, http.StatusBadRequest, "target_cwd kötelező")
		return
	}
	err := s.store.Pickup(r.Context(), id, deviceFrom(r.Context()), clip(req.TargetCwd, maxPath))
	if s.notFoundOr(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	id, ok := handoffID(w, r)
	if !ok {
		return
	}
	if s.notFoundOr(w, r, s.store.Archive(r.Context(), id)) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	ds, err := s.store.Devices(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": ds})
}

// notFoundOr handles the error; true if a response has already been written.
func (s *Server) notFoundOr(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "nincs ilyen handoff")
	default:
		s.internal(w, r, err)
	}
	return true
}
