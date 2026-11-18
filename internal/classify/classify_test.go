package classify

import (
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
)

func TestRailway(t *testing.T) {
	domain := []railway.CustomDomain{{Domain: "alpha.example"}}
	cases := []struct {
		name string
		s    railway.ServiceInstance
		want string
	}{
		{"postgres image", railway.ServiceInstance{SourceImage: "ghcr.io/railwayapp-templates/postgres-ssl:18"}, Database},
		{"redis image", railway.ServiceInstance{SourceImage: "redis:8"}, Database},
		{"database with a domain is still a database", railway.ServiceInstance{SourceImage: "mysql:8", ServiceDomains: []string{"x.up.railway.app"}}, Database},
		{"repo cron", railway.ServiceInstance{SourceRepo: "o/r", CronSchedule: "0 * * * *"}, Cron},
		{"image cron", railway.ServiceInstance{SourceImage: "alpine:3.20", CronSchedule: "0 * * * *"}, Cron},
		{"cron without a source (uploaded)", railway.ServiceInstance{CronSchedule: "0 15 * * *"}, Cron},
		{"custom domain", railway.ServiceInstance{SourceRepo: "o/r", CustomDomains: domain}, Web},
		{"railway domain only", railway.ServiceInstance{SourceRepo: "o/r", ServiceDomains: []string{"x.up.railway.app"}}, Web},
		{"repo, no domain", railway.ServiceInstance{SourceRepo: "o/r"}, Worker},
		{"uploaded, no domain", railway.ServiceInstance{}, Worker},
		{"image, no domain", railway.ServiceInstance{SourceImage: "alpine:latest"}, UtilityImage},
		{"not fooled by a name", railway.ServiceInstance{SourceImage: "ghcr.io/example/postgresify-docs:1"}, UtilityImage},
	}
	for _, c := range cases {
		if got := Railway(c.s); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
