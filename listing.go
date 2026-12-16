package main

import (
	"cmp"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode"
)

func groupHeading(g Group) string {
	heading := g.Name + "_hosts"
	if g.Exclude {
		heading += "  [entire group excluded from -a / --all]"
	}
	return heading
}

func listHosts(w io.Writer, inv Inventory, sel result) {
	excluded := inv.allExclusions()
	if !sel.byGroup {
		// Use the selected groups, even when the table is empty. An excluded
		// host in an otherwise eligible group must not mark the whole group.
		var skipped []string
		for _, g := range inv.Groups {
			if !sel.groups[g.Name] || !g.Exclude {
				continue
			}
			if len(sel.groups) == 1 {
				fmt.Fprintln(w, groupHeading(g))
			} else {
				skipped = append(skipped, g.Name+"_hosts")
			}
		}
		if len(skipped) > 0 {
			fmt.Fprintln(w, "Groups excluded from -a / --all   "+strings.Join(skipped, ", "))
		}
		writeHostTable(w, sel.hosts, excluded)
		return
	}

	// Keep group and host order, including empty groups and unassigned hosts.
	byGroup := make(map[string][]Host)
	for _, h := range inv.Hosts {
		if len(h.Groups) == 0 {
			byGroup[""] = append(byGroup[""], h)
		}
		for _, name := range h.Groups {
			byGroup[name] = append(byGroup[name], h)
		}
	}
	for i, g := range inv.Groups {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, groupHeading(g))
		writeHostTable(w, byGroup[g.Name], excluded)
	}
	if len(inv.Groups) == 0 || len(byGroup[""]) > 0 {
		if len(inv.Groups) > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, "Ungrouped")
		writeHostTable(w, byGroup[""], excluded)
	}
}

// Free-text CSV fields may contain tabs and line breaks. Keep one row per host.
func unsafeDisplay(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

func tableText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unsafeDisplay(r) {
			return ' '
		}
		return r
	}, s))
}

func writeHostTable(w io.Writer, hosts []Host, excluded map[string]string) {
	if len(hosts) == 0 {
		fmt.Fprintln(w, "(no hosts)")
		return
	}
	rows := [][]string{{"HOST", "IP", "USERNAME", "PORT", "GROUPS", "--all EXCLUSION", "CUSTOMER", "LOCATION", "DESCRIPTION"}}
	visible := make([]bool, len(rows[0]))
	for _, h := range hosts {
		row := []string{
			h.Name, h.IP, h.Username, portString(h.Port), cmp.Or(strings.Join(h.Groups, ", "), "-"),
			cmp.Or(excluded[h.Name], "-"), tableText(h.Customer), tableText(h.Location), tableText(h.Description),
		}
		for i, value := range row {
			if value != "" {
				visible[i] = true
			}
		}
		rows = append(rows, row)
	}

	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, row := range rows {
		var cells []string
		for i, value := range row {
			if visible[i] {
				cells = append(cells, cmp.Or(value, "-"))
			}
		}
		fmt.Fprintln(t, strings.Join(cells, "\t"))
	}
	t.Flush()
}
