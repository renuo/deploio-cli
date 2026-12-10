package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/renuo/deploio-cli/internal/deploio"
)

const maxReplicas = 8

// process is one row of the Resources section: the app itself ("web"), a
// worker job or a scheduled job.
type process struct {
	key      string
	kind     string
	name     string
	size     string
	schedule string
}

func (p *appPage) processes() []process {
	list := []process{{key: "web", kind: "web", size: p.app.Size}}
	config := deploio.Map(p.detail, "spec", "forProvider", "config")
	for _, job := range deploio.List(config, "workerJobs") {
		name := deploio.Str(job, "name")
		list = append(list, process{key: "worker/" + name, kind: "worker", name: name,
			size: deploio.First(deploio.Str(job, "size"), "micro")})
	}
	for _, job := range deploio.List(config, "scheduledJobs") {
		name := deploio.Str(job, "name")
		list = append(list, process{key: "scheduled/" + name, kind: "scheduled", name: name,
			size: deploio.First(deploio.Str(job, "size"), "micro"), schedule: deploio.Str(job, "schedule")})
	}
	return list
}

// sizeOf is the size a process would get: the draft, else what it has.
func (p *appPage) sizeOf(proc process) string {
	if size, ok := p.draftSizes[proc.key]; ok {
		return size
	}
	return proc.size
}

func (p *appPage) replicas() int {
	if p.draftReplicas > 0 {
		return p.draftReplicas
	}
	return max(1, p.app.Replicas)
}

// settle drops the parts of the draft that the app already has.
func (p *appPage) settle() {
	current := map[string]string{}
	for _, proc := range p.processes() {
		current[proc.key] = proc.size
	}
	for key, size := range p.draftSizes {
		if have, ok := current[key]; !ok || strings.EqualFold(have, size) {
			delete(p.draftSizes, key)
		}
	}
	if p.draftReplicas == p.app.Replicas {
		p.draftReplicas = 0
	}
	p.drafting = len(p.draftSizes) > 0 || p.draftReplicas > 0
}

// resourcesKey moves between the processes of the Overview tab and changes
// the draft of their size and replicas. Nothing is sent before enter and a
// confirmation.
func (m *Model) resourcesKey(key string) (tea.Cmd, bool) {
	p := m.page
	list := p.processes()
	p.resource = max(0, min(p.resource, len(list)-1))
	proc := list[p.resource]
	atTop := p.offset[pageOverview] == 0

	switch key {
	case "down", "j":
		if !atTop || p.resource == len(list)-1 {
			return nil, false
		}
		p.resource++
		return nil, true
	case "up", "k":
		if !atTop || p.resource == 0 {
			return nil, false
		}
		p.resource--
		return nil, true
	case "+", "=", "-", "_":
		if proc.kind != "web" {
			return m.notify("Only web has replicas. s changes the size of a job.", true), true
		}
		step := 1
		if key == "-" || key == "_" {
			step = -1
		}
		p.draftReplicas = max(1, min(maxReplicas, p.replicas()+step))
	case "s":
		names, _ := m.sizes()
		if p.draftSizes == nil {
			p.draftSizes = map[string]string{}
		}
		p.draftSizes[proc.key] = names[(slices.Index(names, strings.ToLower(p.sizeOf(proc)))+1)%len(names)]
	case "enter":
		if !p.drafting {
			return nil, false
		}
		m.askResources()
		return nil, true
	case "esc":
		if !p.drafting {
			return nil, false
		}
		p.draftSizes, p.draftReplicas, p.drafting = nil, 0, false
		return nil, true
	default:
		return nil, false
	}
	p.settle()
	return nil, true
}

func (m *Model) askResources() {
	p := m.page
	app := p.app
	label := m.appName(app)

	change := deploio.AppChange{WorkerSizes: map[string]string{}, ScheduledSizes: map[string]string{}}
	var rows [][2]string
	for _, proc := range p.processes() {
		size := p.sizeOf(proc)
		changed := !strings.EqualFold(size, proc.size)
		switch proc.kind {
		case "web":
			if changed {
				change.Size = size
			}
			if p.draftReplicas > 0 {
				change.Replicas = new(int32(p.draftReplicas))
			}
			if changed || p.draftReplicas > 0 {
				rows = append(rows, [2]string{"web", fmt.Sprintf("%s ×%d", proc.size, app.Replicas) + sMuted.Render("  →  ") +
					sWarn.Render(fmt.Sprintf("%s ×%d", size, p.replicas()))})
			}
			continue
		case "worker":
			if changed {
				change.WorkerSizes[proc.name] = size
			}
		default:
			if changed {
				change.ScheduledSizes[proc.name] = size
			}
		}
		if changed {
			rows = append(rows, [2]string{proc.kind + " " + proc.name, proc.size + sMuted.Render("  →  ") + sWarn.Render(size)})
		}
	}
	if before, after, ok := m.resourcesTotals(); ok {
		rows = append(rows, [2]string{"Per month", money(before) + sMuted.Render("  →  ") + sBold.Render(money(after)) +
			"  " + sWarn.Render(signed(after-before))})
	}
	width := 0
	for _, row := range rows {
		width = max(width, lipgloss.Width(row[0]))
	}
	m.ask("Apply to "+label+"?", strings.Join(kv(rows, width+1), "\n"), app, "Resources of "+label+" changed", change)
}

func (m Model) resourcesPrice(size string, replicas int) (float64, bool) {
	if m.prices == nil {
		return 0, false
	}
	price, ok := m.prices.App[strings.ToLower(size)]
	return price * float64(replicas), ok
}

// resourcesTotals is the monthly price of web and the workers, now and with
// the draft. Scheduled jobs only run for a moment and are not counted.
func (m Model) resourcesTotals() (before, after float64, ok bool) {
	p := m.page
	if p.app.Paused {
		return 0, 0, false
	}
	for _, proc := range p.processes() {
		if proc.kind == "scheduled" {
			continue
		}
		have, want := 1, 1
		if proc.kind == "web" {
			have, want = p.app.Replicas, p.replicas()
		}
		old, known := m.resourcesPrice(proc.size, have)
		next, nextKnown := m.resourcesPrice(p.sizeOf(proc), want)
		if !known || !nextKnown {
			return 0, 0, false
		}
		before, after = before+old, after+next
	}
	return before, after, true
}

// resourcesText shows what each process of the app runs on, the draft of a
// change and what it would cost.
func (m Model) resourcesText() []string {
	p := m.page
	app := p.app
	inner := m.width - 2
	list := p.processes()
	at := max(0, min(p.resource, len(list)-1))
	cells := func(process, size, replicas, use, cost string) string {
		return "   " + fit(process, 28) + fit(size, 17) + fit(replicas, 22) + fit(use, 22) + cost
	}
	lines := []string{"", section("Resources"),
		sMuted.Render(" " + cells("PROCESS", "  SIZE", "REPLICAS", "USE NOW", alignRight("PER MONTH", priceWidth)))}

	for i, proc := range list {
		size := p.sizeOf(proc)
		changed := !strings.EqualFold(size, proc.size) || (proc.kind == "web" && p.draftReplicas > 0)
		selected := i == at

		name, replicas, blocks, use, cost := proc.kind, "1", "", "-", priceCell(0)
		if proc.name != "" {
			name += " " + proc.name
		}
		switch proc.kind {
		case "web":
			count := p.replicas()
			if !p.drafting {
				count = app.Replicas
			}
			for n := 1; n <= maxReplicas; n++ {
				switch {
				case n > count:
					blocks += sFaint.Render("□")
				case n > app.Replicas:
					blocks += sWarn.Render("■")
				default:
					blocks += sAccent.Render("■")
				}
			}
			replicas = strings.Repeat("■", count) + strings.Repeat("□", maxReplicas-count) + fmt.Sprintf("  ×%d", count)
			blocks += fmt.Sprintf("  ×%d", count)
			if entry, ok := m.usage[appKey(app)]; ok && len(entry.replicas) > 0 {
				cpu, memory := 0.0, 0.0
				for _, r := range entry.replicas {
					cpu, memory = max(cpu, r.CPUPercent), max(memory, r.MemoryPercent)
				}
				use = fmt.Sprintf("mem %.0f%%  cpu %.0f%%", memory, cpu)
			}
			if price, ok := m.resourcesPrice(size, count); ok && !app.Paused {
				cost = priceCell(price)
			}
		case "worker":
			if price, ok := m.resourcesPrice(size, 1); ok && !app.Paused {
				cost = priceCell(price)
			}
		default:
			replicas = proc.schedule
		}
		if changed {
			name += "  changed"
			use = "was " + proc.size
			if proc.kind == "web" {
				use = fmt.Sprintf("was %s ×%d", proc.size, app.Replicas)
			}
		}

		if selected {
			text := "▸ " + strings.TrimPrefix(cells(name, "◂ "+size+" ▸", replicas, use, cost), "   ")
			lines = append(lines, " "+sSelected.Render(fit(" "+text, inner-2)))
			continue
		}
		mark, tone := sBold, sMuted
		if changed {
			tone = sWarn
		}
		title := mark.Render(proc.kind)
		if proc.name != "" {
			title += sMuted.Render(" " + proc.name)
		}
		if changed {
			title += sWarn.Render("  changed")
		}
		sizeText := size
		if changed {
			sizeText = sWarn.Render(size)
		}
		if blocks == "" {
			blocks = sMuted.Render(replicas)
		}
		lines = append(lines, " "+cells(title, "  "+sizeText, blocks, tone.Render(use), tone.Render(cost)))
	}

	lines = append(lines, " "+sFaint.Render(strings.Repeat("─", max(0, inner-2))))
	before, after, known := m.resourcesTotals()
	left, right := sMuted.Render("Estimate for web and workers. Scheduled jobs are not counted."), ""
	if known {
		right = sBold.Render(money(before)) + sMuted.Render(" / month")
	}
	if p.drafting {
		left = sWarn.Render("Not applied yet.") + sMuted.Render(" enter applies it, esc discards it.")
		if known {
			right = sMuted.Render(money(before)+"  →  ") + sBold.Render(money(after)) + sMuted.Render(" / month  ") +
				sWarn.Render(signed(after-before))
		}
	}
	lines = append(lines, spread("   "+left, right+"  ", inner), "")

	return append(lines, m.sizeCards(list[at], p.sizeOf(list[at]))...)
}

// sizeCards shows what each size has, side by side, with the one the
// selected process has and the one it would get.
func (m Model) sizeCards(proc process, draft string) []string {
	names, _ := m.sizes()
	cards := make([]string, 0, len(names))
	for _, name := range names {
		border, tag := cFaint, ""
		switch {
		case name == strings.ToLower(draft) && !strings.EqualFold(draft, proc.size):
			border, tag = cWarn, sWarn.Render(" new")
		case name == strings.ToLower(proc.size):
			border, tag = cGood, sGood.Render(" in use")
		}
		text := sBold.Render(name) + tag
		if memory, cpu, ok := deploio.SizeResources(name); ok {
			text += "\n" + memory + sMuted.Render(" memory") + "\n" + cpu
		}
		if amount, ok := m.resourcesPrice(name, 1); ok {
			text += "\n" + sMuted.Render(money(amount)+" each")
		}
		cards = append(cards, lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
			Padding(0, 1).Width(22).Render(text))
	}
	title := proc.kind
	if proc.name != "" {
		title += " " + proc.name
	}
	lines := []string{"   " + sMuted.Render("Sizes for "+title)}
	for _, line := range strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, cards...), "\n") {
		lines = append(lines, "  "+line)
	}
	return lines
}

func signed(amount float64) string {
	if amount < 0 {
		return "- " + money(-amount)
	}
	return "+ " + money(amount)
}
