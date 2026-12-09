package cli

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
)

var statusHU = map[string]string{
	protocol.StatusWaiting:    "waiting",
	protocol.StatusPicked:     "picked up",
	protocol.StatusSuperseded: "superseded",
	protocol.StatusArchived:   "archived",
}

func cmdList(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("list", ui)
	project := fs.String("project", "", "project key, or . = the project of the current directory")
	device := fs.String("device", "", "machine name")
	status := fs.String("status", "", "waiting | picked | superseded | archived")
	warn := fs.String("warning", "", "warning code, or any")
	q := fs.String("q", "", "search (title, prompts, project, branch, machine)")
	limit := fs.Int("limit", 30, "maximum number of rows")
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_, api, err := connect()
	if err != nil {
		return err
	}
	if *project == "." {
		wd, _ := os.Getwd()
		g, err := gitinfo.Collect(ctx, wd)
		if err != nil {
			return err
		}
		*project = g.ProjectKey
	}
	l, err := api.List(ctx, client.ListParams{Project: *project, Device: *device, Status: *status,
		Warning: *warn, Query: *q, Limit: *limit})
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(ui.Out)
		enc.SetIndent("", "  ")
		return enc.Encode(l)
	}
	if len(l.Handoffs) == 0 {
		ui.Printf("No results.\n")
		return nil
	}
	now := time.Now()
	tw := tabwriter.NewWriter(ui.Out, 0, 4, 2, ' ', 0)
	tw.Write([]byte("ID\tARRIVED\tSTATE AS OF\tMACHINE\tPROJECT\tSTATUS\tTITLE\tWARNINGS\n"))
	for _, h := range l.Handoffs {
		var codes []string
		for _, w := range h.Warnings {
			codes = append(codes, string(w.Code))
		}
		last := time.Time{}
		if h.SessionLastTS != nil {
			last = *h.SessionLastTS
		}
		st := statusHU[h.Status]
		if h.Status == protocol.StatusPicked && len(h.Pickups) > 0 {
			st += ": " + h.Pickups[len(h.Pickups)-1].Device
		}
		tw.Write([]byte(strings.Join([]string{short(h.ID), ago(h.CreatedAt, now), ago(last, now), h.Device,
			h.Project.DisplayName, st, clipRunes(orDash(h.Title), 40), strings.Join(codes, ",")}, "\t") + "\n"))
	}
	return tw.Flush()
}
