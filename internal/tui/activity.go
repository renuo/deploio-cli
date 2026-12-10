package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/renuo/deploio-cli/internal/deploio"
)

// event is one step in the history of an app: a build or a release.
type event struct {
	at     time.Time
	build  bool
	name   string
	status string
	title  string
	detail string
	// until is when the next release replaced this one; zero for the
	// newest release.
	until time.Time
}

// activity merges builds and releases into one timeline, newest first.
// Each release says what changed compared to the one before it.
func activity(builds, releases []deploio.Obj) []event {
	var events []event
	for _, build := range builds {
		status := deploio.Str(build, "status", "atProvider", "buildStatus")
		detail := deploio.Str(build, "metadata", "name")
		if revision := deploio.Str(build, "spec", "forProvider", "sourceConfig", "git", "revision"); revision != "" {
			detail += " · " + shortRevision(revision)
		}
		events = append(events, event{
			at: created(build), build: true, name: deploio.Str(build, "metadata", "name"),
			status: status, title: buildTitle(status), detail: detail,
		})
	}

	ordered := slices.Clone(releases)
	sort.SliceStable(ordered, func(i, j int) bool { return created(ordered[i]).Before(created(ordered[j])) })
	for i, release := range ordered {
		var previous deploio.Obj
		if i > 0 {
			previous = ordered[i-1]
		}
		var until time.Time
		if i+1 < len(ordered) {
			until = created(ordered[i+1])
		}
		events = append(events, event{
			at: created(release), name: deploio.Str(release, "metadata", "name"),
			status: deploio.Str(release, "status", "atProvider", "releaseStatus"),
			title:  strings.Join(releaseChanges(previous, release), ", "),
			detail: deploio.Str(release, "metadata", "name"), until: until,
		})
	}

	sort.SliceStable(events, func(i, j int) bool { return events[i].at.After(events[j].at) })
	return events
}

func created(obj deploio.Obj) time.Time {
	t, _ := time.Parse(time.RFC3339, deploio.Str(obj, "metadata", "creationTimestamp"))
	return t
}

func buildTitle(status string) string {
	switch status {
	case "success":
		return "Build succeeded"
	case "error", "failed", "failure":
		return "Build failed"
	case "running", "building", "pending":
		return "Build running"
	case "":
		return "Build"
	}
	return "Build " + status
}

// releaseChanges says why a release was made: a new build, a new size, a
// changed variable. Values of variables are compared, never shown.
func releaseChanges(previous, release deploio.Obj) []string {
	build := deploio.Str(release, "spec", "forProvider", "build", "name")
	if previous == nil {
		if deploio.Dig(release, "spec", "forProvider", "paused") == true {
			return []string{"Deployed " + build, "Paused"}
		}
		return []string{"Deployed " + build}
	}
	var changes []string
	if build != deploio.Str(previous, "spec", "forProvider", "build", "name") {
		changes = append(changes, "Deployed "+build)
	}

	paused := deploio.Dig(release, "spec", "forProvider", "paused") == true
	if paused != (deploio.Dig(previous, "spec", "forProvider", "paused") == true) {
		changes = append(changes, map[bool]string{true: "Paused", false: "Resumed"}[paused])
	}

	config := deploio.Map(release, "spec", "forProvider", "configuration")
	before := deploio.Map(previous, "spec", "forProvider", "configuration")
	setting := func(obj deploio.Obj, key string) string { return scalar(deploio.Dig(obj, key, "value")) }
	if setting(config, "size") != setting(before, "size") || setting(config, "replicas") != setting(before, "replicas") {
		changes = append(changes, fmt.Sprintf("Scaled to %s ×%s", setting(config, "size"), setting(config, "replicas")))
	}
	if setting(config, "port") != setting(before, "port") {
		changes = append(changes, "Port "+setting(config, "port"))
	}
	if setting(config, "enableBasicAuth") != setting(before, "enableBasicAuth") {
		changes = append(changes, "Basic auth "+onOff(deploio.Dig(config, "enableBasicAuth", "value")))
	}
	if fmt.Sprint(deploio.Dig(config, "healthProbe")) != fmt.Sprint(deploio.Dig(before, "healthProbe")) {
		changes = append(changes, "Changed health probe")
	}

	now, was := variables(config), variables(before)
	var set, removed []string
	for name, value := range now {
		if old, ok := was[name]; !ok || old != value {
			set = append(set, name)
		}
	}
	for name := range was {
		if _, ok := now[name]; !ok {
			removed = append(removed, name)
		}
	}
	if len(set) > 0 {
		slices.Sort(set)
		changes = append(changes, "Set "+strings.Join(set, ", "))
	}
	if len(removed) > 0 {
		slices.Sort(removed)
		changes = append(changes, "Removed "+strings.Join(removed, ", "))
	}

	if len(changes) == 0 {
		if triggered(config) != triggered(before) {
			return []string{"Release retried"}
		}
		return []string{"Released again"}
	}
	return changes
}

// releaseTrigger is set by "retry release"; it is not a change of its own.
const releaseTrigger = "RELEASE_TRIGGER"

func variables(config deploio.Obj) map[string]string {
	out := map[string]string{}
	for _, raw := range deploio.List(config, "env") {
		name := deploio.Str(raw, "value", "name")
		if name != "" && name != releaseTrigger {
			out[name] = fmt.Sprint(deploio.Dig(raw, "value", "value"))
		}
	}
	return out
}

func triggered(config deploio.Obj) string {
	for _, raw := range deploio.List(config, "env") {
		if deploio.Str(raw, "value", "name") == releaseTrigger {
			return fmt.Sprint(deploio.Dig(raw, "value", "value"))
		}
	}
	return ""
}

// when shows a time the way people say it: "Today 10:29", "Yesterday
// 18:02", "Mon 8 Dec 14:00".
func when(t time.Time) string {
	t = t.Local()
	now := time.Now()
	day := func(t time.Time) time.Time { y, m, d := t.Date(); return time.Date(y, m, d, 0, 0, 0, 0, time.Local) }
	switch days := int(day(now).Sub(day(t)).Hours() / 24); {
	case days == 0:
		return "Today " + t.Format("15:04")
	case days == 1:
		return "Yesterday " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Mon 2 Jan 15:04")
	}
	return t.Format("2 Jan 2006 15:04")
}

func (m Model) activityGrid(width, height int) []string {
	p := m.page
	if p.builds == nil && p.releases == nil && (p.loading > 0 || p.buildsErr != nil || p.relErr != nil) {
		return m.waiting(cmpErr(p.buildsErr, p.relErr), "activity")
	}
	rows := make([][]string, len(p.activity))
	for i, e := range p.activity {
		kind := "release"
		if e.build {
			kind = "build"
		}
		rows[i] = []string{when(e.at), kind, e.status, e.title, e.detail, since(e.at) + " ago"}
	}
	columns := []column{{title: "WHEN", style: muted}, {title: "TYPE", style: muted}, {title: "STATUS", style: stateStyle},
		{title: "EVENT", max: 60}, {title: "DETAIL", max: 40, style: muted}, {title: "", style: muted}}
	return grid(columns, rows, p.cursor[pageActivity], p.offset[pageActivity], width, height, "No builds or releases yet.")
}

func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// eventLogs opens the logs of a build, or the app's logs while a release
// was the current one.
func (m *Model) eventLogs(e event) {
	p := m.page
	if p.eventLogs != nil {
		p.eventLogs.stop()
	}
	logs := newLogView(m.client, p.app)
	logs.resize(m.logSize())
	if e.build {
		logs.build, logs.follow = e.name, e.status == "running" || e.status == "pending" || e.status == "building"
		if !e.at.IsZero() {
			logs.since = e.at.Add(-time.Minute)
		}
	} else {
		logs.release, logs.since, logs.until, logs.follow, logs.top = e.name, e.at, e.until, false, true
	}
	p.eventLogs = &logs
}
