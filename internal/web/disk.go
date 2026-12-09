package web

import "fmt"

// diskWarning is a one-line warning when the volume with the bundles is nearly full ("" otherwise).
func (d *Dashboard) diskWarning() string {
	disk := d.store.Blobs.Disk()
	if disk.Total == 0 {
		return ""
	}
	if disk.Free < 1<<30 || disk.Free*10 < disk.Total {
		return fmt.Sprintf("The server's disk is almost full: %s free of %s. New uploads will be refused when it runs out. Old bundles are deleted after %d days (retention_days in server.toml).",
			humanBytes(disk.Free), humanBytes(disk.Total), d.retention)
	}
	return ""
}
