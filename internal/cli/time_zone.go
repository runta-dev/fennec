package cli

import (
	"fennec/internal/board"
	"log"
	"os"
	"strings"
	"time"
)

// systemTimeZone is this computer's IANA time zone ("Asia/Singapore"), or ""
// when it can't tell. macOS and Linux name it by the /etc/localtime link
// (/var/db/timezone/zoneinfo/Asia/Singapore); TZ overrides it.
func systemTimeZone() string {
	if tz, ok := os.LookupEnv("TZ"); ok {
		return zoneName(strings.TrimPrefix(tz, ":"))
	}
	link, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	return zoneName(link)
}

// zoneName takes the IANA name out of a zoneinfo path or a TZ value.
func zoneName(path string) string {
	if _, name, ok := strings.Cut(path, "zoneinfo/"); ok {
		path = name
	}
	if !board.ValidTimeZone(path) {
		return ""
	}
	return path
}

// timeZoneReporter tells the board the Mac's time zone (FEN-469), so the
// owner agent on the cloud computer writes times the person reads in their
// own. It reports when the daemon starts and when the zone changes; between
// those another client (the phone abroad) may have reported its own, which
// it leaves alone. It looks at most once a minute.
type timeZoneReporter struct {
	checked time.Time
	sent    string
	system  func() string
	now     func() time.Time
}

func (z *timeZoneReporter) report(store board.Store) {
	now, system := time.Now, systemTimeZone
	if z.now != nil {
		now = z.now
	}
	if z.system != nil {
		system = z.system
	}
	if !z.checked.IsZero() && now().Sub(z.checked) < time.Minute {
		return
	}
	z.checked = now()
	name := system()
	if name == "" || name == z.sent {
		return
	}
	if _, err := store.SetTimeZone(name); err != nil {
		log.Printf("time zone %s: %v", name, err)
		return
	}
	z.sent = name
}
