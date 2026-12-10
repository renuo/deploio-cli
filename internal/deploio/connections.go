package deploio

import (
	"regexp"
	"strings"
)

// loginInURL finds user and host in URLs like postgres://user:pass@host.example.com/db
var loginInURL = regexp.MustCompile(`://([^/:@]*)[^/@]*@([^/:]+)`)

// ConnectedApps returns, for each service URL, the apps with env vars that
// point to that service. The apps and the URLs are those of one project.
// Databases on a shared server have the same host, so there the user of the
// database must be in the env vars too.
func ConnectedApps(apps []Obj, urls []string) [][]string {
	users, hosts := make([]string, len(urls)), make([]string, len(urls))
	shared := map[string]int{}
	for i, url := range urls {
		if m := loginInURL.FindStringSubmatch(url); m != nil {
			users[i], hosts[i] = m[1], m[2]
			shared[m[2]]++
		}
	}

	connected := make([][]string, len(urls))
	for _, app := range apps {
		var values []string
		for _, variable := range List(app, "spec", "forProvider", "config", "env") {
			if value := Str(variable, "value"); value != "" {
				values = append(values, value)
			}
		}
		holds := func(text string) bool {
			for _, value := range values {
				if strings.Contains(value, text) {
					return true
				}
			}
			return false
		}
		for i, url := range urls {
			if url == "" {
				continue
			}
			byHost := hosts[i] != "" && holds(hosts[i]) && (shared[hosts[i]] == 1 || (users[i] != "" && holds(users[i])))
			if holds(url) || byHost {
				connected[i] = append(connected[i], Str(app, "metadata", "name"))
			}
		}
	}
	return connected
}
