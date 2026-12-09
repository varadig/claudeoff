package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
)

type listPage struct {
	Title, Nav string
	F          map[string]string
	Handoffs   []protocol.Handoff
	NextURL    string
	Devices    []protocol.Device
	Projects   []store.ProjectSummary
	Warnings   []string
	Statuses   []string
	Filtered   bool
	DiskWarn   string
}

var sinceOptions = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

func (d *Dashboard) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := map[string]string{}
	for _, k := range []string{"q", "project", "device", "status", "warning", "since"} {
		f[k] = q.Get(k)
	}
	filter := store.Filter{Project: f["project"], Device: f["device"], Status: f["status"],
		Warning: f["warning"], Query: f["q"], Cursor: q.Get("cursor"), Limit: 50}
	if _, ok := statusLabels[filter.Status]; !ok {
		filter.Status, f["status"] = "", ""
	}
	if _, ok := warnLabels[filter.Warning]; !ok && filter.Warning != "any" {
		filter.Warning, f["warning"] = "", ""
	}
	if dur, ok := sinceOptions[f["since"]]; ok {
		filter.Since = time.Now().Add(-dur)
	} else {
		f["since"] = ""
	}
	l, err := d.store.ListHandoffs(r.Context(), filter)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	devs, err := d.store.Devices(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	projs, err := d.store.Projects(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	p := listPage{DiskWarn: d.diskWarning(), Title: "Handoffs", Nav: "list", F: f, Handoffs: l.Handoffs, Devices: devs, Projects: projs,
		Warnings: []string{"NO_GIT", "NO_GITHUB_REMOTE", "DIRTY_TREE", "UNPUSHED", "SESSION_ACTIVE", "VERSION_MISMATCH"},
		Statuses: []string{"waiting", "picked", "superseded", "archived"}}
	for _, v := range f {
		p.Filtered = p.Filtered || v != ""
	}
	if l.NextCursor != "" {
		next := url.Values{}
		for k, v := range f {
			if v != "" {
				next.Set(k, v)
			}
		}
		next.Set("cursor", l.NextCursor)
		p.NextURL = "/?" + next.Encode()
	}
	d.render(w, "list", http.StatusOK, p)
}

type detailPage struct {
	Title, Nav  string
	H           protocol.Handoff
	Messages    []session.Message
	PreviewErr  string
	CSRF        string
	PullCommand string
}

func (d *Dashboard) detail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !session.ValidID(id) {
		d.fail(w, r, http.StatusNotFound, "No such handoff.")
		return
	}
	h, err := d.store.Handoff(r.Context(), id)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	p := detailPage{Title: h.Title, Nav: "list", H: h, CSRF: csrfToken(w, r),
		PullCommand: "claudeoff pull " + h.ID + " --resume"}
	if h.BundleAvailable {
		p.Messages, err = d.store.Preview(r.Context(), h.ID)
		if err != nil {
			d.log.Warn("preview", "id", h.ID, "err", err)
			p.PreviewErr = "The preview could not be read from the bundle."
		}
	} else {
		p.PreviewErr = "The bundle was deleted after the retention period; only the metadata remains."
	}
	d.render(w, "detail", http.StatusOK, p)
}

func (d *Dashboard) archive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !session.ValidID(id) {
		d.fail(w, r, http.StatusNotFound, "No such handoff.")
		return
	}
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	if err := d.store.Archive(r.Context(), id); err != nil {
		d.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/h/"+id, http.StatusSeeOther)
}

func (d *Dashboard) projects(w http.ResponseWriter, r *http.Request) {
	ps, err := d.store.Projects(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	d.render(w, "projects", http.StatusOK, map[string]any{"Title": "Projects", "Nav": "projects", "Projects": ps})
}

func (d *Dashboard) devices(w http.ResponseWriter, r *http.Request) {
	ds, err := d.store.Devices(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	win, err := d.store.Enrollment(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	pair, err := d.store.PairingState(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	d.render(w, "devices", http.StatusOK, map[string]any{"Title": "Machines", "Nav": "devices", "Devices": ds,
		"ServerOld": serverOlderThan(ds), "Disk": d.store.Blobs.Disk(), "Retention": d.retention, "DiskWarn": d.diskWarning(),
		"Downloads": d.listDownloads(), "Host": r.Host, "CSRF": csrfToken(w, r), "Enroll": win, "Pairing": pair, "EnrollMode": d.mode(r.Context()),
		"Notice": notices[r.URL.Query().Get("notice")]})
}

// howto is the static explanation page; the server address in the examples is the one the browser used.
func (d *Dashboard) howto(w http.ResponseWriter, r *http.Request) {
	d.render(w, "howto", http.StatusOK, map[string]any{"Title": "How it works", "Nav": "howto", "Host": r.Host})
}

var notices = map[string]string{
	"revoked":     "Machine revoked.",
	"deleted":     "Machine deleted.",
	"in-use":      "Cannot delete: the machine still has handoffs or pickups. It stays revoked.",
	"not-revoked": "Revoke the machine first; only revoked machines can be deleted.",
	"opened":      "Pairing code created: run the command on the new machine now.",
	"closed":      "Enrollment closed.",
}

// enrollWindow is how long, and for how many machines, the dashboard button opens enrollment.
const (
	enrollWindowTTL   = 10 * time.Minute
	enrollWindowCount = 1
)

func (d *Dashboard) enrollAction(w http.ResponseWriter, r *http.Request) {
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	var err error
	notice := ""
	switch r.PathValue("action") {
	case "pair":
		if d.mode(r.Context()) == "off" {
			d.fail(w, r, http.StatusConflict, "Self-registration is switched off (enrollment = \"off\" in server.toml).")
			return
		}
		_, err = d.store.CreatePairing(r.Context(), enrollWindowTTL, enrollWindowCount)
		notice = "opened"
	case "close":
		err = d.store.CloseEnrollment(r.Context())
		if err == nil {
			err = d.store.ClosePairing(r.Context())
		}
		notice = "closed"
	default:
		d.fail(w, r, http.StatusNotFound, "No such page.")
		return
	}
	if err != nil {
		d.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices?notice="+notice, http.StatusSeeOther)
}

// deviceAction handles the revoke and delete buttons; delete only works on revoked machines without history.
func (d *Dashboard) deviceAction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		d.fail(w, r, http.StatusNotFound, "No such machine.")
		return
	}
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	notice := ""
	switch r.PathValue("action") {
	case "revoke":
		err, notice = d.store.RevokeDeviceByID(r.Context(), id), "revoked"
	case "delete":
		err, notice = d.store.DeleteDevice(r.Context(), id), "deleted"
	default:
		d.fail(w, r, http.StatusNotFound, "No such page.")
		return
	}
	if errors.Is(err, store.ErrDeviceInUse) {
		err, notice = nil, "in-use"
	}
	if errors.Is(err, store.ErrDeviceActive) {
		err, notice = nil, "not-revoked"
	}
	if errors.Is(err, store.ErrNotFound) {
		d.fail(w, r, http.StatusNotFound, "No such machine.")
		return
	}
	if err != nil {
		d.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices?notice="+notice, http.StatusSeeOther)
}
