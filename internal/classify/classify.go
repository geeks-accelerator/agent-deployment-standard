// Package classify sorts services into the kinds the standard's items apply
// to (STANDARD.md §3, "Decide what applies").
package classify

import (
	"regexp"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
)

// The service kinds.
const (
	Database     = "database"      // a database image: Postgres, Redis, MySQL, MongoDB...
	Cron         = "cron"          // runs on a schedule
	Web          = "web"           // has a domain
	Worker       = "worker"        // built from source, no domain, no schedule
	UtilityImage = "utility-image" // an image with no domain and no schedule
)

var databaseImage = regexp.MustCompile(`(?i)(^|[/_-])(postgres|postgis|redis|valkey|keydb|mysql|mariadb|mongo|mongodb|clickhouse)([:_-]|$)`)

// Railway returns the kind of a Railway service. Order matters: a database is
// a database even if it has a domain, and a scheduled job is cron even when
// it's built from a repo.
func Railway(s railway.ServiceInstance) string {
	switch {
	case s.SourceImage != "" && databaseImage.MatchString(s.SourceImage):
		return Database
	case s.CronSchedule != "":
		return Cron
	case len(s.CustomDomains) > 0 || len(s.ServiceDomains) > 0:
		return Web
	case s.SourceImage != "" && s.SourceRepo == "":
		return UtilityImage
	default:
		return Worker
	}
}
